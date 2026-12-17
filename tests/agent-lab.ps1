# Explicit opt-in for a single test. Only service control needs UAC.
$ErrorActionPreference='Stop'
$before=Get-CimInstance Win32_Service -Filter "Name='ssh-agent'"
if ($before.State -ne 'Stopped' -or $before.StartMode -ne 'Disabled' -or
    $before.PathName -ne "$env:SystemRoot\System32\OpenSSH\ssh-agent.exe" -or
    (Get-AuthenticodeSignature -FilePath $before.PathName).Status -ne 'Valid') {
    throw 'Expected the signed Windows agent stopped and disabled'
}
if ([Security.Principal.WindowsPrincipal]::new([Security.Principal.WindowsIdentity]::GetCurrent()).IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
    throw 'Run this launcher as a standard user'
}
Push-Location (Split-Path $PSScriptRoot)
$lastLab=$env:YAMI_LAB
$lastDeb=$env:YAMI_DEB
$lastAgent=$env:YAMI_WINDOWS_AGENT_LAB
try {
    $deb=(Resolve-Path 'build/ubuntu/deb').Path
    $env:YAMI_DEB=(wsl.exe -d Ubuntu -- wslpath -a ($deb.Replace('\','/')) 2>$null).Trim()
    if($LASTEXITCODE -or !$env:YAMI_DEB.StartsWith('/mnt/')){throw 'WSL path error'}
    $env:YAMI_LAB='1'
    $env:YAMI_WINDOWS_AGENT_LAB='isolated-key'
    go test -run '^$' ./tests
    if($LASTEXITCODE){throw 'Preflight failed'}
    # Fixed service operations. No project code or user input in the elevated process.
    # Restore on a timer even when the non-elevated test runner goes away.
    $serviceOnly=@(
        '$ErrorActionPreference="Stop"; $s=Get-Service -Name ssh-agent;'
        'if ($s.Status -ne "Stopped" -or $s.StartType -ne "Disabled"){exit 2};'
        'try {Set-Service -Name ssh-agent -StartupType Manual; Start-Service -Name ssh-agent; Start-Sleep -Seconds 30}'
        'finally {try {Stop-Service -Name ssh-agent} finally {Set-Service -Name ssh-agent -StartupType Disabled}}'
    ) -join ' '
    $serviceOnly=$serviceOnly.Replace('"',"'")
    $helper=Start-Process -FilePath "$env:SystemRoot\System32\WindowsPowerShell\v1.0\powershell.exe" -WindowStyle Hidden -Verb RunAs -PassThru -ArgumentList @('-NoProfile','-NonInteractive','-Command',$serviceOnly)
    try {
        $until=[DateTime]::UtcNow.AddSeconds(8)
        while ((Get-Service ssh-agent).Status -ne 'Running'){
            if ($helper.HasExited -or [DateTime]::UtcNow -gt $until) {throw 'Agent did not start'}
            Start-Sleep -Milliseconds 125
        }
        go test -count=1 -timeout 18s -v -run '^TestIsolatedSSH$/^WindowsAgent$' ./tests
        if ($LASTEXITCODE) {throw 'System agent test failed'}
    } finally {
        if(!$helper.WaitForExit(45000)){throw 'Service helper timed out; check state'}
        $s=Get-Service 'ssh-agent'
        if ($s.Status -ne 'Stopped' -or $s.StartType -ne 'Disabled') {throw 'Agent restoration unconfirmed'}
        Write-Output 'System agent stopped and disabled.'
    }
} finally {
    $env:YAMI_WINDOWS_AGENT_LAB=$lastAgent
    $env:YAMI_LAB=$lastLab
    $env:YAMI_DEB=$lastDeb
    Pop-Location
}
