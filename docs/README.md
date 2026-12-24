# YamiVPS 文档

**M9.0** · [安全模式](guides/m90.md) · [文件与容器](guides/m90-files.md) · [Nginx 站点与 Compose 项目](guides/m90-sites.md) · [交接与预览构建](../CLAUDE.md) · [M8.8.1 测试记录](development/M8.8.1-validation.md)

以下指南写于 M8.7 至 M8.8。与上面的 M9.0 指南不一致时，以 M9.0 指南为准。

[主机与标签](guides/m871.md) · [管理员模式](guides/m872.md) · [浏览权限](guides/m873.md) · [可恢复删除](guides/m874.md) · [文件管理](guides/m875.md) · [旧版站点配置](guides/m876.md) · [Docker 部署](guides/m88.md)

[简体中文首页](../README.md) · [English](../README_EN.md) · [版本变化](../CHANGELOG.md)

## 1.0 安全修订

- 升级前先读[本次变更](../CHANGELOG.md)和[本机数据位置](../PRIVACY.md)。
- 复核源码时先看[安全边界与测试入口](security/README.md)。复现构建请记录分支和完整提交号。

## 许可与分发

[许可全文](../LICENSE) · [适用范围](../NOTICE) · [第三方声明](../THIRD_PARTY_NOTICES.md) · [名称与标志](../BRANDING.md) · [参与指南](../CONTRIBUTING.md)

## 使用与维护

- [首次接入测试主机](guides/first-connection.md)说明验证顺序、指纹不一致时的处理以及旧版用户的准备工作。
- [数据与隐私](../PRIVACY.md)说明工作区、历史和备份的边界。
- [安全边界](security/README.md)说明本机认证、主机信任和远端权限。[安全反馈](../SECURITY.md)说明如何避免公开敏感资料。

## 工程目录

| 路径 | 用途 |
| --- | --- |
| [cmd/yamivps](../cmd/yamivps) | Windows 桌面入口、会话和业务协调 |
| [frontend](../frontend) | Vue 界面及前端依赖锁文件 |
| [internal](../internal) | SSH、终端、存储、安全、监控和文件传输模块 |
| [installer/current](../installer/current) | RC1 安装、升级和维护程序 |
| [scripts](../scripts) | [隔离构建、测试与核对](development/build.md) |
| [tests](../tests) | 界面测试、隔离夹具、恢复与签名对照 |

阅读[模块边界](development/M7.2.md)、[安装向导](development/M7.3.md)、[迁移与维护](development/M7.4.md)和[恢复复验](development/RC1-Recovery.md)时，请区分各阶段的验收范围。早期记录中的短提交号属于内部开发历史，公开候选分支使用整理后的源码快照。

[历史版本和设计资料](archive/README.md)仅供追溯。构建 M9.0 请使用[预览构建步骤](../CLAUDE.md)，构建 1.0 RC1 请使用 [RC1 构建入口](development/build.md)。
