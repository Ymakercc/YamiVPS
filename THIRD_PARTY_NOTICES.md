# 第三方许可与来源

[项目许可](LICENSE) · [适用范围](NOTICE) · [构建说明](docs/development/build.md)

YamiVPS 的 MPL-2.0 声明适用于项目原创内容。依赖、图标、运行时及其内含组件保留原许可和署名。以下清单说明如何从当前源码核对实际构建。

## Windows 桌面依赖

| 范围 | 来源与核对依据 |
| --- | --- |
| Go 客户端 | [模块版本](go.mod)和[校验记录](go.sum)。按桌面文件实际链接的模块收集 Wails、go-webview2、SFTP、SQLite 等模块声明 |
| Vue 界面 | [前端锁文件](frontend/package-lock.json)。包含 Vue、xterm.js、Lucide 等。保留 Lucide 许可中的 Feather 来源说明 |
| 构建与测试 | 前端锁文件也列出可选平台工具。旧版[窗口夹具](tests/window/package-lock.json)独立使用，不作为 RC1 桌面依赖清单 |
| 系统组件 | Windows Hello、系统 OpenSSH 和 WebView2 运行环境由系统或用户另行提供，不纳入本项目许可 |

[宿主构建脚本](scripts/host.ps1)在临时副本中应用项目的 Wails 安全策略，保留原模块的 MIT 声明。下列子目录有独立许可。仓库保留与锁定版本对应的原文，构建时与 Go 模块副本逐一比对。

| 组件 | 模块与版本 | 上游文件 | 原文 |
| --- | --- | --- | --- |
| WebView 加载器 | go-webview2 v1.0.22 | `webviewloader/LICENSE` | [ISC](licenses/webviewloader-ISC.txt) |
| 通用文件对话框 | Wails v2.17.2 | `internal/go-common-file-dialog/LICENSE` | [MIT](licenses/go-common-file-dialog-MIT.txt) |
| Windows 窗口组件 | Wails v2.17.2 | `internal/frontend/desktop/windows/winc/LICENSE` | [MIT](licenses/winc-MIT.txt) |
| 类型转换 | Wails v2.17.2 | `internal/typescriptify/LICENSE.txt` | [Apache-2.0](licenses/typescriptify-Apache-2.0.txt) |

## 核对与交付

1. 按[构建指南](docs/development/build.md)从干净检出生成 RC1。`dependencies/inventory.csv` 列出 Go 模块及前端锁文件条目。npm 条目包括当前平台未安装的可选包，不能直接用作运行时组件数量。仅用于构建的 Windows x64 esbuild 二进制包沿用同版本 esbuild 主包的 MIT 文本。
2. 核对 `dependencies/notices.txt`。其中包含项目许可、基线提交地址、Go 工具链许可、模块和已安装前端包的许可资料以及上述四项子目录声明。依赖升级后重新检查子目录、嵌入资源和工具链，不能仅沿用本表。
3. 对外分发二进制前，将相关声明随包提供，并确保接收者可以取得相应受 MPL 覆盖的源码。按提交地址验证源码与产物一致。未提交的修改或分支构建需要另行提供准确来源。仅生成本地文件不能证明最终安装包已经交付许可。当前 RC1 未发布正式安装包。

## Third-party notices

Third-party components retain their own licenses. The table links to the original notices for four nested components. A current Windows build records linked Go modules and the frontend lockfile in `dependencies/inventory.csv`. The companion `dependencies/notices.txt` includes the project license, source revision and dependency notices. Check the actual distribution, supply its notices and tell recipients where to obtain the matching covered source, including any modifications.
