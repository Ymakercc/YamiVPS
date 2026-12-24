# YamiVPS 开发交接 · M9.0

这里是 Windows 11 x64 桌面应用的开发预览源码。产品目标是让用户通过简体中文界面管理 Linux VPS，日常查看资源、文件和服务时尽量少敲命令。安全确认必须对应具体主机、身份和操作。

| 项目 | 当前状态 |
| --- | --- |
| 代码来源 | 从 [M8.8.1](https://github.com/Ymakercc/YamiVPS/commit/ff69dd917f5c9dd10be22c9e9a95bbfa43e05c8a) 接着开发，包含此前全部公开版本。最新代码在 main，旧版本的提交见[历史版本](docs/archive/README.md#旧版本的源码) |
| 最新开发版 | M9.0，Windows 文件版本 0.9.0.0，未正式签名。预览通道仍为 87，工作区改为 Preview-M90 |
| 本轮修复 | [均衡与严格两种安全模式](docs/guides/m90.md)、界面锁定、自动重连和终端保留，以及放宽后的[文件管理与容器启停](docs/guides/m90-files.md)、[Nginx 站点与 Compose 项目](docs/guides/m90-sites.md)。授权规则集中在 [approval_windows.go](cmd/yamivps/approval_windows.go)。详见[更新记录](CHANGELOG.md) |
| 上次验证 | M9.0 首个测试版（`7513c8f`）已在真实 Windows 上构建并通过自动测试。之后的改动只在 Wine 中测试过，见[当前状态](README.md#当前状态)。M8.8.1 的[自动化与真实隔离 Docker 验收](docs/development/M8.8.1-validation.md)通过。尚未走完真人 Windows Hello 到隔离目标机的桌面全流程 |
| 文档优先级 | 本页用于构建和接手。[Docker 指南](docs/guides/m88.md)用于当前功能。旧阶段资料里的 RC1 构建、Stable 工作区及预览文件名只适用于对应阶段 |

## 第一轮接手

1. 先核对 `git status -sb` 和 `git log -1 --oneline`，阅读本页、[安全说明](SECURITY.md)和[测试记录](docs/development/M8.8.1-validation.md)。先向维护者用简体中文说明当前状态、待核实项和验证计划。
2. 先在干净的 Windows 工作副本里完成下方构建和本机回归。不要自行连接已保存的 VPS、加载真实密钥、修改服务器、重启电脑或调整其他长稳任务。不要把凭据、生产档案、IP、终端内容或原始测试日志提交到仓库。
3. 首要剩余任务是真人桌面验收。由维护者确认时间与独立测试环境后再进行。Windows Hello 只能由本人在系统窗口操作，无需向开发者发送 PIN、密码或私钥。
4. 合并到 main 或发布安装包前，先取得维护者确认。新增功能、改变授权/数据位置或引入运行依赖前先说明影响并取得确认。若验收失败，先记录复现条件、已确认事实和未知项，再给出最小修复计划。

## 工程地图

| 要查的问题 | 从哪里读 |
| --- | --- |
| 启动、单实例、工作区隔离 | [桌面入口](cmd/yamivps/main_windows.go)、[工作区检查](cmd/yamivps/current_windows.go)、[本地存储](internal/storage)、[系统验证](internal/winconsent) |
| 首页主机、标签和连接 | [管理面板](frontend/ManagementPanel.vue)、[前台会话](frontend/ManagedSession.vue)、[标签](cmd/yamivps/managed_tabs_windows.go)、[SSH](cmd/yamivps/managed_ssh_windows.go) |
| 权限与终端 | [管理员会话](cmd/yamivps/admin_windows.go)、[原生提示](cmd/yamivps/managed_prompt_windows.go)、[终端](cmd/yamivps/shell_windows.go)、[连接策略](docs/guides/m871.md) |
| 监控、历史和诊断 | [监控模块](internal/monitoring)、[趋势](frontend/Performance.vue)、[内存健康](frontend/MemoryHealth.vue)。持续监控和交互管理有不同的身份与重连策略。[管理连接的采样](cmd/yamivps/host_monitor_windows.go)沿用已打开的连接 |
| 备份、恢复与换电脑 | [备份](cmd/yamivps/backup_windows.go)、[可携带导出](cmd/yamivps/portable_windows.go)、[界面](frontend/Preferences.vue) |
| 文件浏览、传输与恢复 | [文件界面](frontend/FileDesk.vue)、[操作与审批](cmd/yamivps/desk_windows.go)、[传输](cmd/yamivps/desk_transport_windows.go)、[回执](cmd/yamivps/file_outcome_windows.go)、[通用读写与上传](cmd/yamivps/host_files_windows.go)及其 [Linux 脚本](cmd/yamivps/scripts/host_files.py)、[YamiVPS 目录的隔离与整理](cmd/yamivps/scripts/managed_files.py) |
| 服务、进程、日志和已有容器 | [运维界面](frontend/OpsDesk.vue)、[后台策略](cmd/yamivps/ops_windows.go)、[Linux 运维](cmd/yamivps/scripts/managed_ops.py) |
| Nginx 站点 | [编辑界面](frontend/SiteConfig.vue)、[表单与模板](frontend/siteForm.ts)、[后台](cmd/yamivps/site_windows.go)、[站点脚本](cmd/yamivps/scripts/nginx_sites.py) |
| Compose 项目 | [界面](frontend/ComposeDesk.vue)、[后台](cmd/yamivps/compose_windows.go)、[项目脚本](cmd/yamivps/scripts/compose_projects.py) |
| 安装、升级与卸载 | [两个版本的差别](installer/current/Edition.cs)、[安装与卸载](installer/current/Product.cs)、[升级与恢复](installer/current/Upgrade.cs)、[测试](installer/current/Tests.cs) |
| Docker 新部署 | [部署表单](frontend/DeployDesk.vue)、[计划与摘要](cmd/yamivps/deploy_windows.go)、[提交与审计](cmd/yamivps/recovery_windows.go)、[Engine 调用](cmd/yamivps/scripts/docker_deploy.py) |

## Windows 上复现预览版

在独立的 PowerShell 7.3+ 窗口、仓库根目录执行。使用 Go 1.27.5、Node.js 22.22.1、npm 10、Git、Python 3、WebView2 和 .NET Framework 4.x x64 C# 编译器。首次运行需要访问依赖源或准备本地缓存。前端两个环境变量必须同时设置。

```powershell
$ErrorActionPreference = 'Stop'
$PSNativeCommandUseErrorActionPreference = $true
$env:VITE_YAMI_M73 = '1'
$env:VITE_YAMI_M87 = '1'
python -I .github/check_docs.py
$privateTemp = & ./scripts/private-temp.ps1 -Prefix 'yamivps-'
$env:TEMP = $privateTemp.FullName
$env:TMP = $env:TEMP
Push-Location frontend
try {
    npm ci --ignore-scripts --no-audit --no-fund
    npm run build
} finally {
    Pop-Location
}
if (!(Test-Path frontend/dist/m87.txt)) { throw 'Missing preview marker' }
New-Item -ItemType Directory -Force cmd/yamivps/web | Out-Null
Copy-Item -LiteralPath frontend/dist -Destination cmd/yamivps/web -Recurse -Force
go test -tags production -count=1 -run '^(TestDeploy|TestVolumeHelper|TestSite)' ./cmd/yamivps
go mod verify
& ./scripts/host.ps1 -Desktop -Current -M87
```

直接运行 Go 测试需要 `cmd/yamivps/web/dist` 内嵌资源。桌面构建脚本从 `frontend/dist` 单独暂存资源。输出为 `build/YamiVPS-M9.0.exe`。若还需临时远程只读版，执行 `./scripts/host.ps1 -Desktop -Current -M87 -RemotePreview`。脚本会执行锁定启动检查。检查 Wails 或宿主策略哈希失败时，请先核对锁定依赖及换行符，保留安全校验。

在自己的电脑上试用时，双击 [test-preview.cmd](scripts/test-preview.cmd)。它把 main 下载到 `%LOCALAPPDATA%\YamiVPS-Test`，运行检查并构建测试版程序，结果保存在同目录的 `results`。它不打开已有工作区，也不结束正在运行的 YamiVPS。需要 Git、PowerShell 7、Go 和 Node.js。仓库为私有时，由 Git 提示登录 GitHub，脚本不保存凭据。

已提交的源码也可用 `./scripts/pipeline.ps1 -Action preview` 在隔离目录中完成测试、构建、许可清单和产物核对，同时生成未签名、因此拒绝安装的[预览版安装包](docs/development/build.md#构建-m90-预览版安装包)。加 `-UI` 会运行三套管理界面测试，需要自备 Playwright。[自动检查](.github/workflows/checks.yml)不运行界面测试、WSL 夹具和真人 Windows Hello。

预览版使用 `%LOCALAPPDATA%\YamiVPS\Preview-M90\Workspace` 和同系列单实例锁。不要覆盖 Stable、并行打开共用档案的旧预览版，或为了测试关闭他人的工作窗口。[RC1 安装包流程](docs/development/build.md)是另一个构建目标。

## 修改前必须理解的约束

- **连接和授权**　首次信任要核对主机指纹。切换已连接的标签保留该连接，前台令牌与待执行确认不能跨主机复用。普通登录账户开启的 [sudo 管理员模式](docs/guides/m872.md)随连接撤销。[sudo 密码](docs/guides/m90.md#需要密码的-sudo)只在授权期间保存在内存中，所有提权调用都经 [admin_windows.go](cmd/yamivps/admin_windows.go) 的 `elevated`，脚本输出第一行后才发送数据，改动须通过使用真实 sudo 的[输入测试](tests/sudo_input.py)。[安全模式](docs/guides/m90.md)决定何时确认、验证和断开。规则只在 [approval_windows.go](cmd/yamivps/approval_windows.go) 中定义，未列出的操作按最高等级处理，新操作须同时加入[严格模式](cmd/yamivps/approval_windows_test.go)和[均衡模式](cmd/yamivps/balanced_windows_test.go)的策略测试。重连必须先核对已保存的主机指纹，且不恢复管理员授权。界面锁定后，所有前台调用仍由 Go 后台拒绝。一次性密码不持久化。
- **两种程序**　本机版默认保护屏幕。临时远程版仅用于浏览，不提供部署与配置写入。应用的远程显示开关无法判断所有第三方远控软件。不能用前端隐藏按钮替代 Go 后台校验。
- **文件与配置**　可读写的路径只在 [host_files.py](cmd/yamivps/scripts/host_files.py) 中判断，界面和 Go 不另设名单。改动须同时通过普通账户和 root 两种身份的[文件测试](tests/host_files.py)，后者只在一次性环境中运行。写入一律先核对版本、备份、再替换，不自动重试。本地记录不新增操作类型，否则旧版 M9.0 无法打开工作区。[可恢复删除](docs/guides/m874.md)保留隔离区与回执。[文件整理与传输](docs/guides/m875.md)限定目标和容量，单文件最大 1 GiB。[Nginx 站点](docs/guides/m90-sites.md)写入后用 `nginx -t` 检查整套配置，不通过就恢复原文件，重载须由用户单独点击。改动须通过使用真实 Nginx 的[站点测试](tests/nginx_sites.py)。
- **Docker**　已有容器的启停规则在 [managed_ops.py](cmd/yamivps/scripts/managed_ops.py)。sudo 会清除 SSH_CONNECTION，所以由登录 shell 作为参数传入，用来识别实际 SSH 端口。部署新容器的限制不变。普通账户需在本机显式开启 sudo，直接 root 登录每次验证。镜像按摘要固定，端口仅发布到服务器回环地址。已有项目的编辑和更新在 [compose_projects.py](cmd/yamivps/scripts/compose_projects.py)，先检查语法，不删除卷和多余容器，不构建镜像，改动须通过使用真实 Docker 的[项目测试](tests/compose_projects.py)。以下限制只针对部署表单。Compose 表单支持 1–4 个服务，由 Compose v2 规范化，再用 Engine 受控创建。不要透传任意 YAML、命令、宿主路径或特权配置。
- **中断**　收到不完整回执时先核对远端状态。不能把超时当成未执行，也不能自动重放。辅助容器仍在时未完成卷会被排除。外部清理后，空闲列表不能证明初始化成功。不要手动重启遗留的初始化容器。
- **公开范围**　遵守 [MPL-2.0](LICENSE)、[第三方声明](THIRD_PARTY_NOTICES.md)和[标志使用说明](BRANDING.md)。启动和交接不要求提交任何用户数据。安全报告使用 [私密渠道](SECURITY.md)。
