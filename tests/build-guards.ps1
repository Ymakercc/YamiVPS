#Requires -Version 7.3
# Destructive cases run on new, disposable copies. Never launch a supplied package.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Directory)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
$root=Split-Path $PSScriptRoot
$inputDir=(Get-Item -LiteralPath $Directory).FullName
& "$root/scripts/verify.ps1" -Directory $inputDir
$temp=[IO.Directory]::CreateTempSubdirectory('yamivps-guards-')
$oldProxy=$env:GOPROXY
$oldWork=$env:GOWORK
function Assert-Rejection([scriptblock]$Check,[string]$Reason) {
    try { & $Check }
    catch {
        if ($_.Exception.Message -cne $Reason) { throw }
        Write-Host "PASS $Reason"
        return
    }
    throw "Expected rejection: $Reason"
}
Push-Location $temp.FullName
try {
    $env:GOWORK='off'
    $env:GOPROXY='off'
    foreach ($path in 'go.mod','go.sum','internal','scripts','cmd') {
        Copy-Item -LiteralPath (Join-Path $root $path) -Destination $temp.FullName -Recurse
    }
    Add-Content -LiteralPath 'scripts/host/policy_windows.go' -Value '// modified in an isolated copy'
    Assert-Rejection { & ./scripts/host.ps1 -Desktop } 'Unexpected host policy'

    # Use a synthetic embed file. No application profile, credentials or real browser are needed.
    $dist=New-Item -ItemType Directory 'cmd/yamivps/web/dist'
    Set-Content -LiteralPath (Join-Path $dist.FullName 'index.html') -Value '<!-- fixture -->'
    go build -tags production -trimpath -buildvcs=false -o ./unmarked.exe ./cmd/yamivps
    $probe=Start-Process -FilePath (Resolve-Path './unmarked.exe').Path -ArgumentList '--smoke' -WindowStyle Hidden -PassThru -Wait
    if ($probe.ExitCode -ne 2) { throw 'Missing host marker was not rejected' }
    Write-Host 'PASS missing host marker rejected (2)'

    $copy=New-Item -ItemType Directory 'copy'
    $setup='YamiVPS-M6.5.1-Setup.exe'
    foreach ($file in 'manifest.json','YamiVPS-M6.5.1.exe','M6.5.1-dependencies/inventory.csv','M6.5.1-dependencies/notices.txt',$setup) {
        $dest=Join-Path $copy.FullName $file
        [void][IO.Directory]::CreateDirectory((Split-Path $dest))
        Copy-Item -LiteralPath (Join-Path $inputDir $file) -Destination $dest
    }
    $verify={ & "$root/scripts/verify.ps1" -Directory $copy.FullName }
    & $verify
    [IO.File]::AppendAllText((Join-Path $copy.FullName $setup),'tamper')
    Assert-Rejection $verify "Invalid output $setup"
    & "$root/scripts/verify.ps1" -Directory $inputDir
} finally {
    Pop-Location
    $env:GOPROXY=$oldProxy
    $env:GOWORK=$oldWork
    $temp.Refresh()
    if ($temp.Exists -and $temp.Name.StartsWith('yamivps-guards-') -and
        $temp.Parent.FullName -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath()) -and
        !($temp.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        Remove-Item -LiteralPath $temp.FullName -Recurse -Force
    }
}
