# ![YamiVPS](docs/images/yamivps.svg)

**在 Windows 桌面管理 Linux VPS。** 查看资源、编辑文件、管理服务和 Docker 容器，需要时再打开终端。服务器上不用安装专门的客户端。

[English](README_EN.md) · [安全模式](docs/guides/m90.md) · [文件与容器](docs/guides/m90-files.md) · [更新记录](CHANGELOG.md) · [安全](SECURITY.md) · [隐私](PRIVACY.md)

> **M9.0 开发预览 · Windows 11 x64 · 简体中文界面 · 未签名**
>
> 这是供测试的源码，没有正式发布，也没有安装包。请先用可以随时重建的测试服务器，不要直接管理业务服务器。已验证和未验证的内容见[当前状态](#当前状态)。

![主机概览，显示处理器、内存、根分区和近期趋势](docs/images/overview.png)

| 文件管理 | Docker 容器 |
| --- | --- |
| [![浏览目录、预览文件并编辑文本](docs/images/files.png)](docs/images/files.png) | [![查看容器状态、端口和资源占用](docs/images/docker.png)](docs/images/docker.png) |

截图来自 M9.0 界面测试，主机和读数都是虚构的。

## 可以做什么

| 任务 | 功能 |
| --- | --- |
| 连接服务器 | 用 Windows SSH Agent 中的密钥，或每次输入密码。首次连接核对主机指纹。最多保存 200 台主机，同时连接 4 台。支持本机 SOCKS5 代理。 |
| 查看运行情况 | 处理器、内存、根分区、网络和近期趋势，以及进程、日志、磁盘和网络诊断。 |
| 使用终端 | 多标签和分屏。切换页面后内容保留。 |
| 管理文件 | 浏览、预览、编辑、上传和下载，支持多选和整个文件夹。管理员模式可以修改 `/etc`、`/var/www` 等目录。覆盖前自动备份，每个文件保留最近 20 份，可以恢复。 |
| 管理服务和进程 | 启动、停止、重启、重载和设置开机启动，结束进程。 |
| 管理 Docker | 启停已有容器，包括由 Compose 创建的容器。通过表单部署 1 到 4 个服务的新项目。 |
| 修改 Nginx | 调整简单静态站点的请求体大小和两项超时。 |

按 <kbd>Ctrl</kbd> + <kbd>K</kbd> 搜索主机、命令和设置。

## 安全设计

- **连接**　主机指纹与保存的不一致时停止连接并隔离该主机。登录密码不保存，私钥留在 Windows SSH Agent。
- **数据**　主机档案加密保存在本机。程序没有自己的云端服务，不上传你的档案。
- **操作**　默认的均衡模式不打断日常操作。重启、停止和覆盖确认一次，高风险操作每次都要 Windows Hello。需要更严格时，可以在设置中切换到严格模式。
- **管理员模式**　使用服务器上已有的免密 sudo，不修改 sudo 配置。断线后不自动恢复授权。

均衡模式锁定界面后仍保持连接，部分数据留在内存中。详见[安全模式](docs/guides/m90.md)。

## 目前的限制

- 编辑文件和管理员模式要求服务器已有 Python 3.8 或更高版本。Docker 部署要求 Docker Engine 28 或更高版本。
- 管理员模式要求服务器已允许免密 sudo，不支持输入 sudo 密码。
- 历史分析、告警和费用提醒只用于「持续监控」主机。通过「添加服务器」加入的主机只显示近期趋势。
- 在 `YamiVPS` 目录以外，不能重命名、移动或删除文件。SSH、账户、网络等关键配置只能查看。
- 占用当前 SSH 端口，或端口无法核实的容器只能查看。
- Nginx 页面打不开带反向代理或证书的站点。保存后不会自动重载服务。
- Docker 部署只接受表单，不能导入已有的 Compose 文件，也不支持私有镜像仓库。
- 本机配置备份不包含通过「添加服务器」加入的主机。

## 当前状态

| 内容 | 状态 |
| --- | --- |
| M9.0 首个测试版（提交 `7513c8f`） | 已在一台 Windows 11 x64 电脑上构建。自动测试 222 项通过，0 项失败，10 项因缺少测试环境而跳过 |
| 之后的提速、Docker 启停和文件管理 | 只在云端用虚构数据测试。在模拟 Windows 的环境中，Go 测试 206 项通过，9 项跳过，11 项失败。这 11 项在修改前的同一环境中同样失败。尚未在真实 Windows 上复测 |
| Windows Hello、真实服务器和长时间运行 | M9.0 尚未验证 |
| ARM64 服务器 | 尚未验证 |
| 签名和安装包 | 尚未提供 |

## 试用

需要 Windows 11 x64、Git、PowerShell 7.3 或更高版本、Go、Node.js 和 WebView2。

下载并双击 [test-preview.cmd](scripts/test-preview.cmd)。它会下载代码、运行自动测试并构建程序，结果和 `YamiVPS-M9.0.exe` 保存在 `%LOCALAPPDATA%\YamiVPS-Test\results`。测试过程不连接服务器，也不打开已有工作区。

程序未签名，Windows 可能提示来源未知。请只运行自己构建的程序，不要为此关闭系统保护。

M9.0 使用独立的工作区。首次打开时为空，可以选择「从旧版导入」。旧版数据不会改动，见[数据与隐私](PRIVACY.md)。

手动构建的步骤和代码结构见[开发说明](CLAUDE.md)。

## 更多资料

[文档目录](docs/README.md) · [Docker 部署](docs/guides/m88.md) · [Nginx 配置](docs/guides/m876.md) · [安全边界](docs/security/README.md) · [参与和反馈](CONTRIBUTING.md) · [历史记录](docs/archive/README.md)

## 开源与分发

本项目的原创源码及原创文档按 [Mozilla Public License 2.0](LICENSE) 提供，范围见 [NOTICE](NOTICE)。可以使用、修改和商用。对外分发可执行程序时，请告知接收者如何获取对应版本受许可的源码，包括已分发的修改。保留原有许可和署名，独立第三方组件遵循各自条款。

[第三方许可](THIRD_PARTY_NOTICES.md) · [名称与标志](BRANDING.md) · [私密报告漏洞](https://github.com/Ymakercc/YamiVPS/security/advisories/new)
