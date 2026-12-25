# 安全反馈 · Security policy

## 报告漏洞

请登录 GitHub，通过 [Report a vulnerability](https://github.com/Ymakercc/YamiVPS/security/advisories/new) 私密报告，不要在公开的 Issue 或拉取请求中披露细节。

请提供提交号、程序内显示的版本、Windows 版本、影响和最小复现步骤。只使用合成数据，不要提交真实地址、密码、私钥、数据库或完整日志。

无法打开表单时，可以开一个 Issue 请求私密联系方式，不要描述漏洞本身。

## 支持的版本

目前只维护 main 上的 0.9.0 预览版。预览版没有签名，也没有正式发布，请不要直接用于业务服务器。

## 保护范围

YamiVPS 会：

- 核对主机指纹，指纹变化时停止连接
- 不保存登录密码，把私钥留在 Windows SSH Agent
- 用当前 Windows 账户加密本机数据
- 在后台检查每个操作的授权，按[安全模式](docs/guides/security-modes.md)要求确认或 Windows Hello

YamiVPS 无法防止：

- 已被控制的电脑、输入法、剪贴板或 Windows 账户读取数据
- 已被控制的服务器返回虚假信息，或收到你发送的密码
- 登录账户本身权限过大。请在服务器上限制账户权限
- 其他人同时修改同一个文件或容器

## Reporting in English

Sign in to GitHub and [report a vulnerability privately](https://github.com/Ymakercc/YamiVPS/security/advisories/new). Include the commit, app version, Windows version, impact and a minimal reproduction with synthetic data. Never send credentials, keys, databases, real host details or full logs. If the form is unavailable, open an issue asking for a private contact without describing the problem.
