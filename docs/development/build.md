# 从源码构建

## 环境

- Windows 11 x64
- PowerShell 7.3 或更高版本、Git
- Go 1.27.5
- Node.js 22.22.1 和 npm 10
- WebView2，以及 .NET Framework 4.x 的 x64 C# 编译器，Windows 11 通常自带

## 一步构建

双击 [test-preview.cmd](../../scripts/test-preview.cmd)。它把 main 下载到 `%LOCALAPPDATA%\YamiVPS-Test`，运行自动测试并构建程序，结果保存在其中的 `results` 文件夹。它不连接服务器，也不打开已有的工作区。

要测试其他分支，在 PowerShell 7 中运行下载目录里的 `scripts/test-preview.ps1 -Branch <分支名>`。

## 手动构建

在仓库根目录执行：

```powershell
$env:VITE_YAMI_M73 = '1'
$env:VITE_YAMI_M87 = '1'
npm ci --prefix frontend --ignore-scripts
npm --prefix frontend run build
./scripts/host.ps1 -Desktop -Current -M87
```

程序输出为 `build/YamiVPS-M9.0.exe`。两个环境变量和 `-M87` 用来选择 0.9.0 的界面，必须同时使用。

直接运行 `go test` 或 `go vet` 前，先把前端产物复制到内嵌目录：

```powershell
New-Item -ItemType Directory -Force cmd/yamivps/web | Out-Null
Copy-Item frontend/dist cmd/yamivps/web -Recurse -Force
```

## 完整构建和安装包

```powershell
./scripts/pipeline.ps1 -Action preview
```

它在隔离目录中完成测试、构建和产物核对，输出到新的 `build/yamivps-*/` 目录：

- `YamiVPS-M9.0.exe`：桌面程序，可以直接运行
- `YamiVPS-M9.0-Setup.exe`：安装包。没有签名，因此会停在「检查环境」，这是预期行为
- `manifest.json`：版本、工具版本和所有输入输出的 SHA-256
- `dependencies/`：依赖清单和许可文本

只有已提交或已加入 Git 索引的文件会参与构建。加 `-Offline` 使用本地依赖缓存，加 `-UI` 运行界面测试。用 `./scripts/verify.ps1 -Directory <输出目录>` 可以重新核对产物。

`-Action current` 构建后续正式版使用的 1.0 通道。它与预览版使用不同的程序目录和工作区，差别集中在 [Edition.cs](../../installer/current/Edition.cs)。

## 发布前要做的事

1. 用代码签名证书签名桌面程序，再构建并签名安装包。
2. 把发布者证书的 SHA-256 写入构建脚本。
3. 使用新的文件版本，同步修改 [Edition.cs](../../installer/current/Edition.cs) 和 [Stamp.cs](../../installer/Stamp.cs)。
4. 在真实 Windows 上测试安装、升级、恢复、卸载和 Windows Hello。
5. 核对随包提供的[第三方许可](../../THIRD_PARTY_NOTICES.md)和源码地址。

## 常见问题

**存储测试提示 `workspace file identity unavailable`**

通常是临时目录使用了带 `~1` 的短路径。在新的 PowerShell 窗口中改用完整路径，再重新运行：

```powershell
$env:TEMP = Join-Path ([Environment]::GetFolderPath('LocalApplicationData')) 'Temp'
$env:TMP = $env:TEMP
```

**Wails 或宿主策略的哈希检查失败**

构建会在临时副本中应用项目的 Wails 安全策略，并核对源文件。请检查依赖版本是否与 `go.mod` 一致，以及换行符是否被 Git 改动，不要跳过检查。
