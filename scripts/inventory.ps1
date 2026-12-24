# Called inside the disposable package stage after the desktop build.
param([switch]$Current, [switch]$Preview, [ValidatePattern('^[a-f0-9]{40}$')][string]$SourceCommit)
$ErrorActionPreference='Stop'
if ($Preview -and !$Current) { throw 'Preview requires -Current' }
$dest=Join-Path (Resolve-Path 'build') $(if($Current){'dependencies'}else{'M6.5.1-dependencies'})
New-Item -ItemType Directory -Force -Path $dest | Out-Null
$entries=[Collections.Generic.List[object]]::new()
$licenses=[Text.StringBuilder]::new()
# Only reviewed paths, relative to the pinned module roots. Never traverse a whole module cache.
$supplements = @{}
if ($Current) {
    if (!$SourceCommit) { throw 'Missing source revision' }
    $supplements = @{
        'github.com/wailsapp/go-webview2' = @{
            'webviewloader/LICENSE' = 'webviewloader-ISC.txt'
        }
        'github.com/wailsapp/wails/v2' = @{
            'internal/frontend/desktop/windows/winc/LICENSE' = 'winc-MIT.txt'
            'internal/go-common-file-dialog/LICENSE' = 'go-common-file-dialog-MIT.txt'
            'internal/typescriptify/LICENSE.txt' = 'typescriptify-Apache-2.0.txt'
        }
    }
    [void]$licenses.AppendLine((Get-Content -Raw -LiteralPath 'NOTICE'))
    [void]$licenses.AppendLine("Source baseline: https://github.com/Ymakercc/YamiVPS/tree/$SourceCommit")
    [void]$licenses.AppendLine((Get-Content -Raw -LiteralPath 'LICENSE'))
    $goRoot = go env GOROOT
    if ($LASTEXITCODE -or !$goRoot) { throw 'Go toolchain unavailable' }
    [void]$licenses.AppendLine('Go standard library').AppendLine((Get-Content -Raw -LiteralPath (Join-Path $goRoot 'LICENSE')))
}
$mods=go version -m $(if($Preview){'build/YamiVPS-M8.8.2.exe'}elseif($Current){'build/YamiVPS.exe'}else{'build/YamiVPS-M6.5.1.exe'})
if($LASTEXITCODE){throw 'Cannot read build info'}
foreach($row in $mods){
    if($row -notmatch '^\s+dep\s+(\S+)\s+(\S+)'){continue}
    $name=$Matches[1]
    $mod=go list -m -f '{{.Dir}}|{{.Version}}|{{.Sum}}' $name
    if($LASTEXITCODE){throw 'Cannot resolve build dependency'}
    $dir,$version,$checksum=$mod -split '\|'
    $licenseFiles=Get-ChildItem -LiteralPath $dir -File | Where-Object Name -Match '^(licen[cs]e|copying|notice)(\.|$)'
    foreach($file in $licenseFiles){
        [void]$licenses.AppendLine("$name $version").AppendLine([IO.File]::ReadAllText($file.FullName))
    }
    $paths = @($licenseFiles | ForEach-Object Name)
    if ($Current -and !$paths.Count) { throw "Missing license for $name" }
    if ($supplements.ContainsKey($name)) {
        foreach ($relative in ($supplements[$name].Keys | Sort-Object)) {
            $upstream = Join-Path $dir $relative
            $copy = Join-Path 'licenses' $supplements[$name][$relative]
            if ((Get-FileHash -LiteralPath $upstream).Hash -cne (Get-FileHash -LiteralPath $copy).Hash) {
                throw "Review changed component license: $name/$relative"
            }
            [void]$licenses.AppendLine("$name $version / $relative").AppendLine((Get-Content -Raw -LiteralPath $copy))
            $paths += $relative
        }
        $supplements.Remove($name)
    }
    $entries.Add([pscustomobject]@{Type='Go';Name=$name;Version=$version;License=($paths -join ',');Integrity=$checksum})
}
if ($supplements.Count) { throw 'Review nested licenses after module change' }
$packages=(Get-Content -LiteralPath 'frontend/package-lock.json' -Raw |ConvertFrom-Json -AsHashtable).packages
foreach($key in $packages.Keys){
    if(!$key){continue}
    $pkg=$packages[$key]
    $name=($key -split 'node_modules/')[-1]
    $entries.Add([pscustomobject]@{Type='npm';Name=$name;Version=$pkg.version;License=$pkg.license;Integrity=$pkg.integrity})
    $dir=Join-Path 'frontend' $key
    if(Test-Path -LiteralPath $dir){
        $files=Get-ChildItem -LiteralPath $dir -File |Where-Object Name -Match '^(licen[cs]e|copying|notice)(\.|$)'
        # The platform binary uses the same release's top-level esbuild MIT text.
        if ($Current -and !$files -and $name -ceq '@esbuild/win32-x64') {
            $parent = $packages['node_modules/esbuild']
            if ($parent.version -cne $pkg.version -or $parent.license -cne 'MIT' -or $pkg.license -cne 'MIT') {
                throw 'Review esbuild binary license'
            }
            $files = Get-ChildItem -LiteralPath 'frontend/node_modules/esbuild' -File |
                Where-Object Name -Match '^LICENSE(\.|$)'
        }
        if ($Current -and !$files) { throw "Review missing npm license: $name" }
        foreach($file in $files){[void]$licenses.AppendLine("$name $($pkg.version)").AppendLine([IO.File]::ReadAllText($file.FullName))}
    }
}
$entries|Export-Csv -LiteralPath (Join-Path $dest 'inventory.csv') -Encoding utf8BOM
$licenses.ToString()|Set-Content -LiteralPath (Join-Path $dest 'notices.txt') -Encoding utf8
$entries|Group-Object Type|Select-Object Name,Count
$entries|Where-Object {!$_.License}|Select-Object Type,Name,Version
