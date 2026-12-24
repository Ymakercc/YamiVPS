#Requires -Version 7.3
# Internal consistency only. This check never executes the artifact or establishes publisher trust.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Directory)
$ErrorActionPreference='Stop'
$PSNativeCommandUseErrorActionPreference=$true
$dir = (Get-Item -LiteralPath $Directory).FullName
$manifest = Get-Content -LiteralPath (Join-Path $dir 'manifest.json') -Raw | ConvertFrom-Json -AsHashtable
$preview=$manifest.action -ceq 'preview'
$current=$preview -or $manifest.action -ceq 'current'
$version=if ($preview) {'0.9.0.0'} elseif ($current) {'1.0.0.0'} else {'6.5.1.0'}
if ($manifest.channel -cne 'internal' -or $manifest.version -cne $version -or
    $manifest.platform -cne 'windows/amd64' -or $manifest.commit -cnotmatch '^[0-9a-f]{40}$' -or
    $manifest.action -cnotin 'build','package','current','preview') { throw 'Invalid internal build record' }
$app = 'YamiVPS-M6.5.1.exe'
$files = @($app,'M6.5.1-dependencies/inventory.csv','M6.5.1-dependencies/notices.txt')
if ($manifest.action -eq 'package') { $files += 'YamiVPS-M6.5.1-Setup.exe' }
if ($preview) {
    $app='YamiVPS-M9.0.exe'
    $files=@($app,'YamiVPS-M9.0-Setup.exe','dependencies/inventory.csv','dependencies/notices.txt')
} elseif ($current) {
    $app='YamiVPS.exe'
    $files=@($app,'YamiVPS-Setup.exe','dependencies/inventory.csv','dependencies/notices.txt')
}
if ($manifest.outputs.Count -ne $files.Count) { throw 'Unexpected outputs' }
foreach ($file in $files) {
    $item = Get-Item -LiteralPath (Join-Path $dir $file)
    if (!$item.Length -or $item.Attributes -band [IO.FileAttributes]::ReparsePoint -or
        (Get-FileHash -LiteralPath $item.FullName).Hash -cne $manifest.outputs[$file]) { throw "Invalid output $file" }
}
$root = Split-Path $PSScriptRoot
foreach ($file in 'go.mod','go.sum','frontend/package-lock.json','scripts/host/policy_windows.go','scripts/host.ps1','cmd/yamivps/main_windows.go') {
    if (!$manifest.inputs.Contains($file)) { throw "Missing input $file" }
}
$licenseInputs = @()
if ($current) {
    $licenseInputs = @('LICENSE','NOTICE','licenses/go-common-file-dialog-MIT.txt',
        'licenses/typescriptify-Apache-2.0.txt','licenses/webviewloader-ISC.txt','licenses/winc-MIT.txt')
    $notices = Get-Content -Raw -LiteralPath (Join-Path $dir 'dependencies/notices.txt')
    if (!$notices.Contains("Source baseline: https://github.com/Ymakercc/YamiVPS/tree/$($manifest.commit)")) {
        throw 'Source revision missing from notices'
    }
    foreach ($file in $licenseInputs) {
        if (!$manifest.inputs.Contains($file)) { throw "Missing input $file" }
        $text = Get-Content -Raw -LiteralPath (Join-Path $root $file)
        if ([string]::IsNullOrWhiteSpace($text) -or !$notices.Contains($text)) { throw "Missing notice $file" }
    }
}
foreach ($file in $manifest.inputs.Keys) {
    if (($file -cnotin $licenseInputs -and $file -cnotmatch '^(go\.(mod|sum)|(cmd|frontend|installer|internal|scripts)/[a-zA-Z0-9_./-]+|tests/(ui-test|management-ui|connection-ui)\.cjs)$') -or
        $file -match '(^|/)\.{1,2}(/|$)') { throw 'Unexpected input path' }
    if ((Get-FileHash -LiteralPath (Join-Path $root $file)).Hash -cne $manifest.inputs[$file]) { throw "Input mismatch $file" }
}
$binary = Get-Item -LiteralPath (Join-Path $dir $app)
$metadata = go version -m $binary.FullName | Select-Object -Skip 1
if ($binary.VersionInfo.ProductName -cne 'YamiVPS' -or $binary.VersionInfo.FileVersion -cne $manifest.version -or
    !($metadata -match '^\s+=>\s+\./build/[a-f0-9]{32}/wails\s') -or !($metadata -match 'build\s+-tags=production$') -or
    !($metadata -match 'build\s+GOARCH=amd64$') -or !($metadata -match 'build\s+GOOS=windows$') -or
    $metadata -match '(?i)[a-z]:[\\/]') { throw 'Unexpected host metadata' }
