#Requires -Version 7.3
[CmdletBinding()]
param(
    [Parameter(Mandatory)][ValidateSet('test','build','package','current','preview')][string]$Action,
    [switch]$Offline, [switch]$UI
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
if (!$IsWindows -or ![Environment]::Is64BitProcess) { throw 'Windows x64 required' }

# Only source files from the index are eligible. Never copy a working profile or old dist.
$root = Split-Path $PSScriptRoot
$temp = & "$PSScriptRoot/private-temp.ps1" -Prefix 'yamivps-'
$envNames = @('TEMP','TMP','VITE_YAMI_M73','VITE_YAMI_M87','GOOS','GOARCH','GOAMD64','GOWORK','GOFLAGS','CGO_ENABLED','GOTOOLCHAIN','GOPROXY',
              'YAMI_SCALE','YAMI_LAB','YAMI_VERIFY_ROUTE','YAMI_WINDOWS_AGENT_LAB','YAMI_READ_AGENT')
$previous = @{}
foreach ($name in $envNames) { $previous[$name] = [Environment]::GetEnvironmentVariable($name) }
Push-Location $root
try {
    # Go deliberately ignores go.mod in the OS temp root.
    $env:TEMP=[IO.Directory]::CreateDirectory((Join-Path $temp.FullName '.tmp')).FullName
    $env:TMP=$env:TEMP
    $env:GOOS='windows'
    $env:GOARCH='amd64'
    $env:GOAMD64='v1'
    $env:CGO_ENABLED='0'
    $env:GOFLAGS='-mod=readonly'
    $env:GOWORK='off'
    $env:GOTOOLCHAIN='local'
    foreach ($name in $envNames -like 'YAMI_*') { [Environment]::SetEnvironmentVariable($name,$null) }
    if ($Offline) { $env:GOPROXY='off' }

    $commit = git rev-parse --verify HEAD
    $inputs = [ordered]@{}
    $untracked = git ls-files --others --exclude-standard -- frontend cmd internal scripts installer
    if ($untracked) { throw 'Untracked build input. Review and add intended source files to the index first.' }
    # The preview shares the RC1 licence checks and host policy, never its channel or workspace.
    $preview = $Action -eq 'preview'
    $current = $preview -or $Action -eq 'current'
    $uiTests = @(if ($preview) { 'tests/management-ui.cjs','tests/connection-ui.cjs','tests/balanced-ui.cjs' } else { 'tests/ui-test.cjs' })
    $paths = git ls-files -- go.mod go.sum frontend cmd internal scripts installer @uiTests
    if ($current) {
        $paths += @(git ls-files -- LICENSE NOTICE 'licenses/*.txt')
    }
    foreach ($path in $paths) {
        if ($path -notmatch '^[a-zA-Z0-9_./-]+$' -or $path -match '(^|/)(\.{1,2}|node_modules|dist|build)(/|$)') {
            throw "Unexpected build input $path"
        }
        $item = Get-Item -LiteralPath $path
        if ($item.PSIsContainer -or $item.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw "Invalid source $path" }
        $dest = Join-Path $temp.FullName $path
        [void][IO.Directory]::CreateDirectory((Split-Path $dest))
        Copy-Item -LiteralPath $item.FullName -Destination $dest
        $inputs[$path] = (Get-FileHash -LiteralPath $dest).Hash
    }
    Set-Location -LiteralPath $temp.FullName
    $env:VITE_YAMI_M73 = $(if ($current) { '1' })
    $env:VITE_YAMI_M87 = $(if ($preview) { '1' })
    $tools = [ordered]@{go=(go version);node=(node --version);npm=(npm.cmd --version);pwsh=$PSVersionTable.PSVersion.ToString()}
    $options = @('ci','--prefix','frontend','--ignore-scripts','--no-audit','--no-fund')
    if ($Offline) { $options += '--offline' }
    npm.cmd @options
    npm.cmd --prefix frontend run build
    $web = New-Item -ItemType Directory 'cmd/yamivps/web'
    Copy-Item -LiteralPath 'frontend/dist' -Destination $web.FullName -Recurse
    # Resolve only production Windows dependencies. Verify before building the policy overlay.
    go list -tags production -deps -test ./internal/... ./cmd/yamivps | Out-Null
    go mod verify
    go test -tags production -count=1 ./internal/... ./cmd/yamivps
    go vet -tags production ./internal/... ./cmd/yamivps
    if ($UI -and $preview) {
        foreach ($test in $uiTests) { node $test }
    } elseif ($UI) {
        foreach ($scale in '1','1.5') {
            $env:YAMI_SCALE=$scale
            node tests/ui-test.cjs
        }
    }
    if ($Action -eq 'test') { return }

    & ./scripts/host.ps1 -Desktop -Current:$current -M87:$preview
    if ($Action -eq 'package') { & ./installer/build.ps1 }
    & ./scripts/inventory.ps1 -Current:$current -Preview:$preview -SourceCommit $commit
    $app = 'YamiVPS-M6.5.1.exe'
    $outputs = @($app,'M6.5.1-dependencies/inventory.csv','M6.5.1-dependencies/notices.txt')
    if ($Action -eq 'package') { $outputs += 'YamiVPS-M6.5.1-Setup.exe' }
    $version='6.5.1.0'
    if ($preview) {
        # Unsigned internal preview. The installer keeps refusing unsigned packages.
        $version='0.9.0.0'
        & ./installer/current/build.ps1 -Preview
        $outputs=@('YamiVPS-M9.0.exe','YamiVPS-M9.0-Setup.exe','dependencies/inventory.csv','dependencies/notices.txt')
    } elseif ($current) {
        $version='1.0.0.0'
        & ./installer/current/build.ps1
        $outputs=@('YamiVPS.exe','YamiVPS-Setup.exe','dependencies/inventory.csv','dependencies/notices.txt')
    }
    $hashes = [ordered]@{}
    foreach ($file in $outputs) { $hashes[$file] = (Get-FileHash -LiteralPath "build/$file").Hash }
    foreach ($path in $inputs.Keys) {
        if ((Get-FileHash -LiteralPath $path).Hash -ne $inputs[$path] -or
            (Get-FileHash -LiteralPath (Join-Path $root $path)).Hash -ne $inputs[$path]) { throw "Source changed: $path" }
    }
    $record = [ordered]@{
        channel='internal'; version=$version; platform='windows/amd64'; commit=$commit
        action=$Action; ui=[bool]$UI; tools=$tools; inputs=$inputs; outputs=$hashes
    }
    $record | ConvertTo-Json -Depth 5 | Set-Content -LiteralPath 'build/manifest.json' -Encoding utf8NoBOM
    if ((git -C $root rev-parse --verify HEAD) -ne $commit) { throw 'Source revision changed' }
    & ./scripts/verify.ps1 -Directory (Resolve-Path 'build').Path
    # Use a fresh destination per build. Publish the manifest last.
    $parent = [IO.Directory]::CreateDirectory((Join-Path $root 'build'))
    if ($parent.Attributes -band [IO.FileAttributes]::ReparsePoint) { throw 'Output must be a local directory' }
    $folder = New-Item -ItemType Directory (Join-Path $parent.FullName $temp.Name)
    foreach ($file in $outputs + 'manifest.json') {
        $dest = Join-Path $folder.FullName $file
        [void][IO.Directory]::CreateDirectory((Split-Path $dest))
        Copy-Item -LiteralPath "build/$file" -Destination $dest
    }
    & ./scripts/verify.ps1 -Directory $folder.FullName
    Write-Host "Internal $Action verified at $($folder.FullName)"
} finally {
    Pop-Location
    foreach ($name in $envNames) { [Environment]::SetEnvironmentVariable($name,$previous[$name]) }
    $temp.Refresh()
    if ($temp.Exists -and $temp.Name.StartsWith('yamivps-') -and
        $temp.Parent.FullName -eq [IO.Path]::TrimEndingDirectorySeparator([IO.Path]::GetTempPath()) -and
        !($temp.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
        Remove-Item -LiteralPath $temp.FullName -Recurse -Force
    }
}
