#Requires -Version 7.3
# Every pipeline action must select files that verify.ps1 accepts. Uses placeholder artifacts,
# so it builds and starts nothing. Runs on Windows and Linux, and needs Git and Go.
$ErrorActionPreference = 'Stop'
$root = Split-Path $PSScriptRoot
$temp = [IO.Directory]::CreateTempSubdirectory('yamivps-inputs-')

function Test-Record([string]$Action, [Collections.IDictionary]$Inputs) {
    $current = $Action -in 'current','preview'
    $folder = if ($current) { 'dependencies' } else { 'M6.5.1-dependencies' }
    $files = @("$folder/inventory.csv", "$folder/notices.txt") + @(switch ($Action) {
        'preview' { 'YamiVPS-M9.0.exe','YamiVPS-M9.0-Setup.exe' }
        'current' { 'YamiVPS.exe','YamiVPS-Setup.exe' }
        'package' { 'YamiVPS-M6.5.1.exe','YamiVPS-M6.5.1-Setup.exe' }
        'build' { 'YamiVPS-M6.5.1.exe' }
    })
    $commit = '0' * 40
    $notices = "Source baseline: https://github.com/Ymakercc/YamiVPS/tree/$commit`n"
    foreach ($file in @('LICENSE','NOTICE') + @(Get-ChildItem licenses -Filter *.txt | ForEach-Object { "licenses/$($_.Name)" })) {
        $notices += Get-Content -Raw -LiteralPath $file
    }
    $outputs = [ordered]@{}
    foreach ($file in $files) {
        $dest = Join-Path $temp.FullName $file
        [void][IO.Directory]::CreateDirectory((Split-Path $dest))
        [IO.File]::WriteAllText($dest, $(if ($file -like '*notices.txt') { $notices } else { 'placeholder' }))
        $outputs[$file] = (Get-FileHash -LiteralPath $dest).Hash
    }
    $version = switch ($Action) { 'preview' { '0.9.0.0' } 'current' { '1.0.0.0' } default { '6.5.1.0' } }
    [ordered]@{channel='internal'; version=$version; platform='windows/amd64'; commit=$commit; action=$Action; inputs=$Inputs; outputs=$outputs} |
        ConvertTo-Json -Depth 5 | Set-Content -LiteralPath (Join-Path $temp.FullName 'manifest.json') -Encoding utf8NoBOM
    try { & "$root/scripts/verify.ps1" -Directory $temp.FullName 2>$null }
    catch { return $_.Exception.Message }
    return 'accepted'
}
function Assert-Result([string]$Name, [string]$Actual, [string]$Expected) {
    if ($Actual -cnotlike $Expected) { throw "$Name`: expected '$Expected', got '$Actual'" }
    Write-Host "PASS $Name"
}

Push-Location $root
try {
    $selected = @{}
    foreach ($action in 'test','build','package','current','preview') {
        $paths = @(& ./scripts/inputs.ps1 -Action $action)
        & ./scripts/check-inputs.ps1 -Action $action -Path $paths
        $selected[$action] = [ordered]@{}
        foreach ($path in $paths) { $selected[$action][$path] = (Get-FileHash -LiteralPath $path).Hash }
        Write-Host "PASS $action selects $($paths.Count) allowed files"
        # The placeholder is not a Go program. Reaching that check means that every input passed.
        if ($action -ne 'test') { Assert-Result "$action record" (Test-Record $action $selected[$action]) '*"go*"*non-zero exit code*' }
    }
    foreach ($name in 'management-ui','connection-ui','balanced-ui') {
        if (!$selected.preview.Contains("tests/$name.cjs")) { throw "Preview does not record $name" }
    }

    $hash = $selected.preview['tests/balanced-ui.cjs']
    $rejected = @(
        @('preview','tests/unlisted.cjs','Input not allowed for preview: tests/unlisted.cjs'),
        @('preview','tests/Balanced-ui.cjs','Input not allowed for preview: tests/Balanced-ui.cjs'),
        @('preview','tests/ui-test.cjs','Input not allowed for preview: tests/ui-test.cjs'),
        @('current','tests/balanced-ui.cjs','Input not allowed for current: tests/balanced-ui.cjs'),
        @('build','LICENSE','Input not allowed for build: LICENSE'),
        @('preview','tests/../balanced-ui.cjs','Input path has a . or .. segment: tests/../balanced-ui.cjs'),
        @('preview','scripts/../tests/balanced-ui.cjs','Input path has a . or .. segment: scripts/../tests/balanced-ui.cjs')
    )
    foreach ($case in $rejected) {
        $action, $path, $reason = $case
        $inputs = [ordered]@{}
        foreach ($key in $selected[$action].Keys) { $inputs[$key] = $selected[$action][$key] }
        $inputs[$path] = $hash
        Assert-Result "$action rejects $path" (Test-Record $action $inputs) $reason
    }
    $selected.preview['tests/balanced-ui.cjs'] = '0' * 64
    Assert-Result 'changed content rejected' (Test-Record 'preview' $selected.preview) 'Input mismatch tests/balanced-ui.cjs'
} finally {
    Pop-Location
    Remove-Item -LiteralPath $temp.FullName -Recurse -Force
}
# The rejected placeholder leaves a non-zero $LASTEXITCODE, which GitHub Actions would report.
exit 0
