#Requires -Version 7.3
# Each case runs in its own process. Only ephemeral loopback SSH and a user-scoped pipe.
[CmdletBinding()]
param(
    [ValidateSet('eof','reset','restart','delayed_restart','host','auth','invalid','boot','exit','clean',
                 'lock','cancel','fast','disabled','slow','slow-lock','slow-cancel','idle','pty','legacy-root')]
    [string[]]$Cases=@('eof','host','auth','invalid','cancel')
)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
$root=Split-Path $PSScriptRoot
$temp=& "$PSScriptRoot/../scripts/private-temp.ps1" -Prefix 'yamivps-recovery-'
$old=@{}
foreach ($key in 'TEMP','TMP','GOWORK','GOPROXY','GOFLAGS','GOTOOLCHAIN','CASE_LOCAL','YAMI_VERIFY_ROUTE','YAMI_READ_AGENT','YAMI_LAB') {
    $old[$key]=[Environment]::GetEnvironmentVariable($key)
}
Push-Location $temp.FullName
try {
    # Go deliberately ignores go.mod in the OS temp root.
    $env:TEMP=[IO.Directory]::CreateDirectory((Join-Path $temp.FullName '.tmp')).FullName
    $env:TMP=$env:TEMP
    $env:GOWORK='off'
    $env:GOPROXY='off'
    $env:GOFLAGS='-mod=readonly'
    $env:GOTOOLCHAIN='local'
    $env:YAMI_VERIFY_ROUTE=$null
    $env:YAMI_READ_AGENT=$null
    $env:YAMI_LAB=$null
    # No frontend or credentials are needed by the fixture.
    foreach ($path in 'go.mod','go.sum','internal') {
        Copy-Item -LiteralPath (Join-Path $root $path) -Destination $temp.FullName -Recurse
    }
    $dist=New-Item -ItemType Directory 'cmd/yamivps/web/dist'
    Set-Content -LiteralPath (Join-Path $dist.FullName 'index.html') -Value '<!-- isolated recovery tests -->'
    Copy-Item -LiteralPath "$root/cmd/yamivps/scripts" -Destination 'cmd/yamivps' -Recurse
    Copy-Item -Path "$root/cmd/yamivps/*.go" -Destination 'cmd/yamivps'
    foreach ($fixture in Get-ChildItem -LiteralPath "$PSScriptRoot/recovery" -Filter '*_windows_test.go' -File) {
        $target=Join-Path 'cmd/yamivps' ('qa_'+$fixture.Name)
        if (Test-Path -LiteralPath $target) { throw 'Fixture name collision' }
        Copy-Item -LiteralPath $fixture.FullName -Destination $target
    }
    go test -tags production,recovery -c -o ./recovery.exe ./cmd/yamivps
    foreach ($case in $Cases) {
        $env:CASE_LOCAL=$case.ToLowerInvariant() -replace '^slow-', ''
        $name=if ($case -in 'fast','disabled','slow','slow-lock','slow-cancel','idle') { 'TestSlowPolicy' } else { 'TestLocalReconnect' }
        Write-Host "Testing $case"
        & ./recovery.exe "-test.run=^$name$" '-test.v' '-test.timeout=130s'
    }
} finally {
    Pop-Location
    foreach ($key in $old.Keys) { [Environment]::SetEnvironmentVariable($key,$old[$key]) }
    $temp.Refresh()
    if ($temp.Exists -and $temp.Name.StartsWith('yamivps-recovery-') -and
        $temp.Parent.FullName -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath()) -and
        !($temp.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        Remove-Item -LiteralPath $temp.FullName -Recurse -Force
    }
}
