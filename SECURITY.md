# 安全反馈 · Security policy

> M9.0 是未签名开发预览。先核对[授权范围与交接说明](CLAUDE.md)、[安全模式](docs/guides/m90.md)及[M8.8.1 隔离验证边界](docs/development/M8.8.1-validation.md)。切勿直接在生产主机运行验收。

**请登录 GitHub，通过 [Report a vulnerability](https://github.com/Ymakercc/YamiVPS/security/advisories/new) 私密报告漏洞。** 请勿在公开 Issue、讨论区或拉取请求中披露细节。

请提供提交号、程序内显示的版本、Windows 版本、最小复现步骤、预期与实际结果以及影响范围。只使用合成数据。即使通过私密渠道，也请勿提交真实主机、密码、PIN、令牌、私钥、数据库或完整日志。

如无法打开表单，请从[安全公告页面](https://github.com/Ymakercc/YamiVPS/security/advisories)重试。若仍无法提交，仅在 Issues 请求私密联系渠道，不描述漏洞或受影响的系统。

M8.6 网络查询只有接口、监听和 nftables 摘要三个固定入口。只读脚本单独嵌入，不接收计划、命令或授权票据。变更计划只存在于当前视图。主机信息与规则计数无法证明网络安全或实际可达性。执行防火墙变更、重启或关机未开放。日志来源仅能用于读取，不能直接提交管理动作。

M8.6 服务和容器管理使用本次会话的允许名单。进程终止要求可用的稳定句柄。所有变更均经单独核对，管理链路保护采用保守规则，无法推断全部自定义依赖或脚本行为。应用无法消除远端并发修改与末次检查之间的时间差，不能保证目标主机或守护进程给出的信息属实。仅在可恢复的隔离环境使用此预览。[操作与限制](docs/guides/m86.md)

M8.6 自由终端具有远端账户的实际权限，独立批准一个终端即允许在其有效期内执行任意命令。只有当前窗口、当前页面和目标分屏可以发送输入。浏览器侧只接收键盘及输入法提交事件，不回传终端模拟器生成的数据。每次粘贴另行核对。应用不能防止被控制的客户端、输入法或服务器伪造信息。

M8.6 图形文件写入要求目标服务器现有的 Python 3 及 Linux 安全文件接口，仅适用于受信的独占私有目录。不能抵御同一用户的并发恶意改写、受控 SSH 服务端或管理员。共享写入、系统目录编辑和自动重载不在范围内。[凭据研究](docs/security/m82-credentials.md)仅记录候选方案。

M8.6 的[独立预览](docs/guides/m86.md)只在专用构建中注册管理接口。每次连接要求原生目标确认和 Windows Hello。旧版登录策略仍禁止 root。预览入口不支持密码持久化、自动重试、交互问答或隐式提权。真实服务器、同用户恶意进程和受控操作系统超出本机模拟验证所能证明的范围。

M9.0 是当前复核对象，没有发布正式签名安装包。上方标注 M8.6 的段落描述当时的规则，其中文件、容器、Nginx 和 Compose 的规则已由[文件与容器](docs/guides/m90-files.md)和[站点与项目](docs/guides/m90-sites.md)取代，sudo 密码的处理见[安全模式](docs/guides/m90.md#需要密码的-sudo)。遇到指纹冲突、验签失败或恢复异常时，停止相应操作并保留本机原件。请勿关闭安全检查或在真实业务主机上复现问题。

[安全边界](docs/security/README.md) · [数据与隐私](PRIVACY.md) · [项目许可](LICENSE)

## Reporting in English

Sign in to GitHub and [report a vulnerability privately](https://github.com/Ymakercc/YamiVPS/security/advisories/new). Include the commit, app version, Windows version, impact and a minimal reproduction using synthetic data. Never send credentials, keys, databases, real host details or full logs.

If the form is unavailable, check the [Advisories page](https://github.com/Ymakercc/YamiVPS/security/advisories). Request a private contact channel without revealing details if necessary. Keep security findings out of public issues and pull requests.
