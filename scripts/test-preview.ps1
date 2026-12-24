#Requires -Version 7.3
# Updates the download made by test-preview.cmd, then runs the checks and builds the
# unsigned preview. Fixtures are local. It never opens a saved workspace, contacts a
# server, stops a running YamiVPS or changes Windows settings.
[CmdletBinding()]
param(
    [string]$Branch = 'claude/project-thread-8fme1y',
    [switch]$NoUpdate, [switch]$SkipBuild
)
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $false
[Console]::OutputEncoding = [Text.UTF8Encoding]::new($false)
$repository = 'https://github.com/Ymakercc/YamiVPS.git'
$source = Split-Path $PSScriptRoot
$local = [Environment]::GetFolderPath('LocalApplicationData')
$base = Join-Path $local 'YamiVPS-Test'

function Stop-Check([string]$Text) { Write-Host $Text -ForegroundColor Red; exit 1 }

if (!$IsWindows -or ![Environment]::Is64BitProcess) { Stop-Check '需要在 64 位 Windows 上运行。' }
foreach ($tool in @(@('git','Git.Git'), @('go','GoLang.Go'), @('node','OpenJS.NodeJS.LTS'), @('npm.cmd','OpenJS.NodeJS.LTS'))) {
    if (!(Get-Command $tool[0] -CommandType Application -ErrorAction Ignore)) {
        Stop-Check "缺少 $($tool[0])。请运行 winget install $($tool[1])，然后重新打开本脚本。"
    }
}

# Only the script's own download follows the branch. Another checkout is tested as it is.
if (!$NoUpdate -and $source -eq (Join-Path $base 'source')) {
    if ((git -C $source remote get-url origin) -ne $repository) { Stop-Check "下载目录的来源不符，请先检查 $source" }
    if (git -C $source status --porcelain) { Stop-Check "下载目录里有未提交的修改，没有更新。请先处理 $source" }
    Write-Host '正在获取最新代码…'
    $before = git -C $source rev-parse HEAD
    git -C $source fetch --quiet origin "refs/heads/$Branch"
    if ($LASTEXITCODE) { Stop-Check '无法获取最新代码。请检查网络，或用有权限的 GitHub 账户登录后重试。' }
    git -C $source checkout --quiet --detach FETCH_HEAD
    if ($LASTEXITCODE) { Stop-Check '无法切换到最新代码。' }
    if ((git -C $source rev-parse HEAD) -ne $before) {
        # Continue with the version that belongs to the new code.
        & (Get-Process -Id $PID).Path -NoLogo -NoProfile -ExecutionPolicy Bypass -File $PSCommandPath -Branch $Branch -NoUpdate -SkipBuild:$SkipBuild
        exit $LASTEXITCODE
    }
}

$commit = git -C $source rev-parse HEAD
$results = Join-Path $base "results/$(Get-Date -Format 'yyyyMMdd-HHmmss')"
$results = (New-Item -ItemType Directory -Path $results).FullName
$steps = [Collections.Generic.List[object]]::new()

# Runs one step, keeps its whole output in a file and shows only what matters.
function Invoke-Step([string]$Name, [string]$Log, [scriptblock]$Body) {
    Write-Host "▶ $Name" -ForegroundColor Cyan
    $file = Join-Path $results $Log
    $watch = [Diagnostics.Stopwatch]::StartNew()
    $ok = $false
    try {
        $global:LASTEXITCODE = 0
        & $Body *>&1 | ForEach-Object { "$_" } | Set-Content -LiteralPath $file -Encoding utf8NoBOM
        $ok = $LASTEXITCODE -eq 0
    } catch { Add-Content -LiteralPath $file -Value "$_" -Encoding utf8NoBOM }
    $steps.Add([pscustomobject]@{ Name=$Name; Passed=$ok; Seconds=[int]$watch.Elapsed.TotalSeconds; Log=$file })
    if ($ok) { Write-Host "  通过，$([int]$watch.Elapsed.TotalSeconds) 秒" -ForegroundColor Green }
    else {
        Write-Host "  未通过，日志在 $file" -ForegroundColor Red
        Get-Content -LiteralPath $file -Tail 12 | ForEach-Object { Write-Host "    $_" }
    }
    $script:passed = $ok
}

$names = @('TEMP','TMP','VITE_YAMI_M73','VITE_YAMI_M87','GOOS','GOARCH','CGO_ENABLED','GOFLAGS','GOWORK','GOTOOLCHAIN','NO_COLOR') +
    @(Get-ChildItem Env: | Where-Object Name -Like 'YAMI_*' | ForEach-Object Name)
$previous = @{}
foreach ($name in $names) { $previous[$name] = [Environment]::GetEnvironmentVariable($name) }
$private = $null
$rows = @()
$app = $null
Push-Location $source
try {
    # YAMI_* variables opt in to tests that use an agent, WSL or a real host.
    foreach ($name in $names -like 'YAMI_*') { [Environment]::SetEnvironmentVariable($name, $null) }
    $env:VITE_YAMI_M73 = '1'
    $env:VITE_YAMI_M87 = '1'
    $env:GOOS = 'windows'
    $env:GOARCH = 'amd64'
    $env:CGO_ENABLED = '0'
    $env:GOFLAGS = '-mod=readonly'
    $env:GOWORK = 'off'
    $env:NO_COLOR = '1' # plain text in the log files
    $env:GOTOOLCHAIN = 'auto' # downloads the version named in go.mod if needed
    # Identity checks need the long path and a directory that only this account can write.
    $env:TEMP = Join-Path $local 'Temp'
    $env:TMP = $env:TEMP
    $private = & ./scripts/private-temp.ps1 -Prefix 'yamivps-'
    $env:TEMP = $private.FullName
    $env:TMP = $env:TEMP

    Write-Host "`n测试版本 $($commit.Substring(0,12))，首次运行需要下载依赖，请耐心等待。`n"
    Invoke-Step '安装前端依赖' '1-npm.txt' { npm.cmd ci --prefix frontend --ignore-scripts --no-audit --no-fund }
    if ($passed) { Invoke-Step '检查类型并构建界面' '2-frontend.txt' { npm.cmd --prefix frontend run build } }
    if ($passed) {
        Remove-Item -LiteralPath 'cmd/yamivps/web' -Recurse -Force -ErrorAction Ignore
        New-Item -ItemType Directory -Path 'cmd/yamivps/web' | Out-Null
        Copy-Item -LiteralPath 'frontend/dist' -Destination 'cmd/yamivps/web' -Recurse
        Invoke-Step '校验 Go 依赖' '3-modules.txt' { go mod verify }
        Invoke-Step '静态检查' '4-vet.txt' { go vet -tags production ./internal/... ./cmd/yamivps }
        Invoke-Step '自动测试（约几分钟）' '5-tests.txt' { go test -tags production -count=1 -timeout 20m -v ./internal/... ./cmd/yamivps }
        $rows = @(Get-Content -LiteralPath (Join-Path $results '5-tests.txt'))
        if (!$SkipBuild) {
            Invoke-Step '构建测试版程序并检查启动' '6-build.txt' {
                & (Get-Process -Id $PID).Path -NoLogo -NoProfile -ExecutionPolicy Bypass -File ./scripts/host.ps1 -Desktop -Current -M87
            }
            if ($passed) {
                # A separate copy, so that trying it never blocks the next build.
                $app = Join-Path $results 'YamiVPS-M9.0.exe'
                Copy-Item -LiteralPath 'build/YamiVPS-M9.0.exe' -Destination $app
            }
        }
    }
} finally {
    Pop-Location
    foreach ($name in $names) { [Environment]::SetEnvironmentVariable($name, $previous[$name]) }
    if ($private -and $private.Name.StartsWith('yamivps-')) {
        Remove-Item -LiteralPath $private.FullName -Recurse -Force -ErrorAction Ignore
    }
}

# Skipped tests are counted on their own. They are never reported as passed.
$count = { param($kind) @($rows | Where-Object { $_ -match "^--- ${kind}: " }) }
$failedTests = @(& $count 'FAIL')
$failedSteps = @($steps | Where-Object { !$_.Passed })
$report = @("版本 $commit", "系统 $([Environment]::OSVersion.VersionString)", '') +
    @($steps | ForEach-Object { "$($_.Passed ? '通过' : '未通过')  $($_.Name)  $($_.Seconds) 秒" }) +
    @('', "自动测试：通过 $(@(& $count 'PASS').Count)，未通过 $($failedTests.Count)，跳过 $(@(& $count 'SKIP').Count)") + $failedTests
if ($app) { $report += @('', "测试版程序：$app", "SHA-256 $((Get-FileHash -LiteralPath $app).Hash)") }
$report += @('', '未包含：真人 Windows Hello、真实服务器、界面点击测试。')
$summary = Join-Path $results '结果.txt'
$report | Set-Content -LiteralPath $summary -Encoding utf8BOM
Write-Host ''
$report | ForEach-Object { Write-Host $_ }
Write-Host "`n结果保存在 $summary"
if ($failedSteps.Count) { Write-Host '有检查未通过。请把「结果.txt」和对应日志发回排查。日志中可能有本机用户名和目录。' -ForegroundColor Yellow; exit 1 }
Write-Host '全部检查通过。' -ForegroundColor Green
exit 0
