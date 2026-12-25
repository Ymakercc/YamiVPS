<p align="center"><img src="docs/images/yamivps.svg" alt="YamiVPS"></p>

<p align="center"><b>在 Windows 桌面上管理你的 Linux VPS</b><br>
资源监控、文件、终端、Docker 和 Nginx，都在一个窗口里完成</p>

<p align="center">
<a href="LICENSE"><img alt="许可证 MPL-2.0" src="https://img.shields.io/badge/license-MPL--2.0-7c83f7"></a>
<img alt="平台 Windows 11 x64" src="https://img.shields.io/badge/platform-Windows%2011%20x64-3a86c8">
<img alt="状态 预览版" src="https://img.shields.io/badge/status-preview-d9903d">
</p>

<p align="center"><b>简体中文</b> · <a href="README_EN.md">English</a> · <a href="docs/README.md">文档</a> · <a href="CHANGELOG.md">更新记录</a></p>

![主机概览，显示处理器、内存、根分区和近期趋势](docs/images/overview.png)

YamiVPS 通过 SSH 连接服务器，把常用的运维操作做成图形界面。服务器上不用安装客户端，主机信息加密保存在你自己的电脑上。

> [!NOTE]
> 目前是 0.9.0 预览版，还没有签名的安装包，需要从源码构建。请先在测试服务器上使用，已验证的范围见[测试状态](docs/development/testing.md#测试状态)。

## 功能

- **资源监控**　处理器、内存、磁盘和流量的实时数据、历史曲线与告警
- **文件管理**　浏览、编辑、上传和下载，支持整个文件夹。覆盖前自动备份，随时可以恢复
- **SSH 终端**　多标签和分屏，切换页面后内容不丢失
- **Docker**　启停容器和 Compose 项目，编辑 Compose 文件，拉取镜像并更新
- **Nginx**　新建和编辑站点，保存时自动检查配置，出错时恢复原文件
- **服务与进程**　查看日志，启动、停止和重启服务，结束进程
- **备份与迁移**　导出用口令加密的配置，在另一台电脑上导入

| 文件管理 | Docker 容器 | Nginx 站点 |
| --- | --- | --- |
| [![浏览目录、预览文件并编辑文本](docs/images/files.png)](docs/images/files.png) | [![查看容器状态、端口和资源占用](docs/images/docker.png)](docs/images/docker.png) | [![编辑站点的域名、上传大小和配置文本](docs/images/nginx.png)](docs/images/nginx.png) |

## 快速开始

需要 Windows 11 x64、[Git](https://git-scm.com)、[PowerShell 7.3+](https://learn.microsoft.com/powershell/)、[Go](https://go.dev) 和 [Node.js](https://nodejs.org)。

1. 下载 [test-preview.cmd](scripts/test-preview.cmd) 并双击运行。它会下载源码、运行自动测试并构建程序。
2. 打开 `%LOCALAPPDATA%\YamiVPS-Test\results` 里最新的文件夹，运行 `YamiVPS-M9.0.exe`。
3. 按[入门指南](docs/guides/getting-started.md)添加第一台服务器。

也可以克隆仓库后[手动构建](docs/development/build.md)。

## 安全

- 首次连接时核对主机指纹，之后指纹有变化就停止连接。
- 登录密码不保存，私钥留在 Windows SSH Agent 中。
- 重启、停止和覆盖文件前会确认，高风险操作需要 Windows Hello。
- 没有云端账号，也不会上传你的主机信息。

详见[安全模式](docs/guides/security-modes.md)和[数据与隐私](PRIVACY.md)。发现漏洞请[私密报告](SECURITY.md)。

## 文档

| 使用 | 开发 |
| --- | --- |
| [入门指南](docs/guides/getting-started.md) | [从源码构建](docs/development/build.md) |
| [文件管理](docs/guides/files.md) | [代码结构](docs/development/architecture.md) |
| [Docker 与 Compose](docs/guides/docker.md) | [测试](docs/development/testing.md) |
| [Nginx 站点](docs/guides/nginx.md) | [参与贡献](CONTRIBUTING.md) |
| [监控与告警](docs/guides/monitoring.md) | |
| [备份与换电脑](docs/guides/backup.md) | |

## 参与贡献

欢迎[提交问题](https://github.com/Ymakercc/YamiVPS/issues/new/choose)、改进文档或发起拉取请求。开始前请看[贡献指南](CONTRIBUTING.md)。

## 许可证

[MPL-2.0](LICENSE)。可以使用、修改和商用，分发修改过的程序时需要提供相应源码。另见[第三方许可](THIRD_PARTY_NOTICES.md)和[名称与标志](BRANDING.md)。
