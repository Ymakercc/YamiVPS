param([switch]$Restore)
$ErrorActionPreference='Stop'
Push-Location (Split-Path $PSScriptRoot)
try {
    if($Restore){
        npm.cmd ci --prefix m1/web --no-audit --no-fund --ignore-scripts
        if($LASTEXITCODE){throw 'npm restore failed'}
        go mod download
        if($LASTEXITCODE){throw 'go restore failed'}
    }
    npm.cmd --prefix m1/web run build
    if($LASTEXITCODE){throw 'webview assets failed'}
    go test -tags production -count=1 ./m1
    if($LASTEXITCODE){throw 'desktop tests failed'}
    & .\m0\build.ps1 -Desktop
    & .\m5\build.ps1
} finally {Pop-Location}
