# Windows 开发构建与迁移

[返回项目](../../README.md) · [模块边界与连接回归](M7.2.md) · [版本记录](../archive/README.md)

**1.0 RC1 使用 current 构建入口，输出仅供内部验证。**

使用 Windows 11 x64、Git、PowerShell 7.3 或更高版本、Go 1.27.5、Node.js 22.22.1、npm 10、WebView2 和 .NET Framework 4.x x64 C# 编译器。

## 构建 1.0 RC1

从干净的 Git 检出根目录执行。首次构建需要从依赖源还原锁定的模块。如已备好缓存，在命令末尾加 -Offline。

```powershell
./scripts/pipeline.ps1 -Action current
```

成功后在终端打印的独立目录中核对 `manifest.json` 的 `action=current`、`version=1.0.0.0` 和 `channel=internal`。桌面程序为 `YamiVPS.exe`。`YamiVPS-Setup.exe` 没有签名，环境检查拒绝安装属于预期行为。禁止关闭系统保护或跳过签名校验。

## 构建 M9.0 预览版安装包

```powershell
./scripts/pipeline.ps1 -Action preview
```

输出目录包含 `YamiVPS-M9.0.exe` 和 `YamiVPS-M9.0-Setup.exe`，清单为 `action=preview`、`version=0.9.0.0`。安装包没有签名，会在“检查环境”停止，这是预期行为。自用时直接运行 `YamiVPS-M9.0.exe`。

预览版和正式版的差别集中在 [Edition.cs](../../installer/current/Edition.cs)，两者可以同时安装，互不识别对方的升级包、暂存和恢复材料。

| | 预览版 | 正式版 |
| --- | --- | --- |
| 程序目录 | `%LOCALAPPDATA%\Programs\YamiVPS-Preview` | `%LOCALAPPDATA%\Programs\YamiVPS` |
| 工作区 | `Preview-M90`，与直接运行的预览版相同 | `Stable` |
| 名称 | YamiVPS 预览版 | YamiVPS |
| 可接受的升级 | 0.x 中更高的版本 | 1.x 中更高的版本 |

发布前仍要完成：

1. 取得代码签名证书和时间戳服务。先签名桌面程序，再构建安装包，因为安装包内嵌程序摘要。最后签名安装包。
2. 审查并加入发布者证书的 SHA-256。当前构建脚本固定留空，不接受从命令行或环境传入。
3. 每个发布版使用新的文件版本，同步修改 [Edition.cs](../../installer/current/Edition.cs)、[Stamp.cs](../../installer/Stamp.cs) 及构建和核对脚本。同版本不能互相升级。
4. 在真实 Windows 上用签名包验收安装、升级、断电恢复、卸载，以及真人 Windows Hello。

### Windows 临时目录使用短路径时

若存储测试报告 `workspace file identity unavailable`，请先核对当前 PowerShell 的 `$env:TEMP` 和 `$env:TMP`。当系统返回带 `~1` 的 8.3 短路径时，测试目录的字面路径可能与 Windows 根据句柄返回的完整路径不一致。经确认出现此情况，可在单独的 PowerShell 窗口仅为本次构建指定当前用户真实、已存在的本地临时目录。

```powershell
$env:TEMP = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Temp'
$env:TMP = $env:TEMP
./scripts/pipeline.ps1 -Action current
```

关闭该窗口即可结束本次环境设置。若仍失败，停止构建并检查路径、目录权限及重解析点。不要放宽工作区身份校验，也不要改动真实工作区。

## 其他入口

从 Git 检出的仓库根目录运行。以下命令分别独立执行，打包时已包含桌面测试与构建。

| 任务 | PowerShell 命令 |
| --- | --- |
| 前端类型检查、Go 测试、Vet | `./scripts/test.ps1` |
| 增加 100% 与 150% 缩放离线界面测试 | `./scripts/test.ps1 -UI` |
| 构建并核对未签名的 M9.0 预览版和安装包 | `./scripts/pipeline.ps1 -Action preview` |
| 维护旧版 6.5.1 桌面程序 | `./scripts/build.ps1` |
| 维护旧版 6.5.1 安装器 | `./scripts/package.ps1` |
| 对照本地源码与产物清单 | `./scripts/verify.ps1 -Directory $dir` |
| 旧版 6.5.1 负向验证 | `./tests/build-guards.ps1 -Directory $dir` |

测试、构建和打包均可加 `-Offline`，需事先准备 Windows 依赖缓存。首次还原允许访问依赖源。可选的 `-UI` 需要 Node 能解析 Playwright，以及已安装的 Chromium 或指向本机 Chrome 的 `YAMI_CHROME`。Playwright 仅用于测试，不进入产品锁文件或安装包。

### 复核本次打包

将 `$dir` 设为成功提示中的完整输出目录。以下命令复核 RC1 和两档界面缩放。

```powershell
./scripts/pipeline.ps1 -Action current -Offline -UI
$dir = Read-Host '输入上一步显示的输出目录'
./scripts/verify.ps1 -Directory $dir
```

每次构建使用独立临时目录和新的 `build/yamivps-*/` 输出目录。构建只复制索引中列出的源码文件，内容取自当前工作目录。新文件需要先审核并加入索引。清单中的 commit 表示基线，实际输入以逐文件摘要为准。独立复测应使用干净检出。测试不会默认启用 WSL、系统 Agent 或真实网络预检。

- `manifest.json` 记录内部通道、文件版本、平台、构建基线、工具版本、锁文件和输入输出 SHA-256。
- `dependencies/inventory.csv` 记录 Go 链接模块和 npm 锁文件条目。npm 条目含跨平台可选包。许可文本来自本次已有的模块和实际还原的前端包，保存在 `notices.txt`。
- 产物目录只包括桌面程序、可选安装器、清单和许可资料。校验失败时丢弃该批产物。清单仅核对本地一致性。生产发布仍需独立签名、签发者校验与发布验收。

## 分发材料复核

RC1 的 `dependencies/notices.txt` 包含 [NOTICE](../../NOTICE)、[MPL-2.0 全文](../../LICENSE)、对应的源码提交地址、Go 许可与依赖声明。四份[子组件许可](../../THIRD_PARTY_NOTICES.md)按锁定模块逐字节核对。原文缺失或不一致时会中止构建，请先查明差异。文件路径及摘要也记录在 `manifest.json`。核对旧构建时请检出对应提交，使用同一版本的验证脚本。

正式分发前必须从干净检出构建，确认提交已可供接收者获取，核对桌面文件、安装器和声明来自同一批次。为最终用户提供对应源码和第三方声明，测试实际下载和安装过程能否取得这些文件。独立分支或修改版需要核对并更新源码地址。仅供内部测试的安装器仍会阻止未签名安装。

## 原路径迁移

| M6.5.1 路径或用法 | M7.1 对应位置 |
| --- | --- |
| `m1/build.ps1 -Restore` | [scripts/package.ps1](../../scripts/package.ps1)，每次隔离还原 |
| `m0/build.ps1 -Desktop` | [scripts/build.ps1](../../scripts/build.ps1)，内部调用受控宿主构建 |
| `m0/host` | [scripts/host](../../scripts/host) |
| `m1/*.go` 与 `m1/scripts` | [cmd/yamivps](../../cmd/yamivps)，包内测试随源码保留 |
| `m1/web` 与 `m1/ui-test.cjs` | [frontend](../../frontend) 与 [tests/ui-test.cjs](../../tests/ui-test.cjs) |
| `m1/inventory.ps1` | [scripts/inventory.ps1](../../scripts/inventory.ps1)，在临时目录内自动执行 |
| `m1/verify-update.ps1` | [scripts/verify-update.ps1](../../scripts/verify-update.ps1)，保留签名升级预检 |
| `m0/window`、`m0/lab.ps1`、`m0/agent-lab.ps1` | [tests](../../tests)，实验程序独立运行 |
| `m5` 与 `m5/build.ps1` | [installer](../../installer)，使用统一打包入口 |
| `m1/README.md` | [M1 历史记录](../archive/M1.md) |

### 受控宿主

[宿主构建](../../scripts/host.ps1)检查 Wails 两个源文件与本地策略的 SHA-256，以及插入点的出现次数。仅在临时副本中替换 Wails，编译桌面时注入 `main.hardened=1`。源码树不保存生成的版本对象、`web/dist` 或模块替换文件。缺失策略标记的桌面程序启动时返回 2。

[接口基线](../../cmd/yamivps/contract_windows_test.go)锁定原版 70 个导出方法签名和合成工作区、备份样本的 JSON 摘要。接口确需调整时先审查兼容性，保留旧样本做迁移验证。

### 可选的 WSL 桌面夹具

仅在独立、干净且已准备好实验环境的副本中使用。旧脚本直接运行 Go 测试，需要手动准备包内嵌入资源。下列命令仅准备资源，不启动 WSL 或修改系统服务。

```powershell
npm.cmd ci --prefix frontend --ignore-scripts --no-audit --no-fund
npm.cmd --prefix frontend run build
New-Item -ItemType Directory -Path cmd/yamivps/web
Copy-Item -LiteralPath frontend/dist -Destination cmd/yamivps/web -Recurse
```

实验室启动脚本和 Windows Agent 管理脚本始终独立于日常构建。请先审查隔离环境及系统变更范围。真实 VPS 验证、真人 Windows Hello 和发行签名均另行验收。
