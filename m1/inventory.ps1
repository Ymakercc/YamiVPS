# Run in PowerShell 7 from the repository root after building.
$ErrorActionPreference='Stop'
$dest=Join-Path (Resolve-Path 'build') 'M6.5.1-dependencies'
New-Item -ItemType Directory -Force -Path $dest | Out-Null
$entries=[Collections.Generic.List[object]]::new()
$licenses=[Text.StringBuilder]::new()
$mods=go version -m build/YamiVPS-M6.5.1.exe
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
    $entries.Add([pscustomobject]@{Type='Go';Name=$name;Version=$version;License=($licenseFiles.Name -join ',');Integrity=$checksum})
}
$packages=(Get-Content -LiteralPath 'm1/web/package-lock.json' -Raw |ConvertFrom-Json -AsHashtable).packages
foreach($key in $packages.Keys){
    if(!$key){continue}
    $pkg=$packages[$key]
    $name=($key -split 'node_modules/')[-1]
    $entries.Add([pscustomobject]@{Type='npm';Name=$name;Version=$pkg.version;License=$pkg.license;Integrity=$pkg.integrity})
    $dir=Join-Path 'm1/web' $key
    if(Test-Path -LiteralPath $dir){
        $files=Get-ChildItem -LiteralPath $dir -File |Where-Object Name -Match '^(licen[cs]e|copying|notice)(\.|$)'
        foreach($file in $files){[void]$licenses.AppendLine("$name $($pkg.version)").AppendLine([IO.File]::ReadAllText($file.FullName))}
    }
}
$entries|Export-Csv -LiteralPath (Join-Path $dest 'inventory.csv') -Encoding utf8BOM
$licenses.ToString()|Set-Content -LiteralPath (Join-Path $dest 'notices.txt') -Encoding utf8
$entries|Group-Object Type|Select-Object Name,Count
$entries|Where-Object {!$_.License}|Select-Object Type,Name,Version
