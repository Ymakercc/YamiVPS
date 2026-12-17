# 数据与隐私

[项目首页](README.md) · [安全反馈](SECURITY.md)

本文说明 Windows 版 1.0 RC1 的存储与连接边界。

## 本机保存什么

当前 Windows 用户的数据目录位于 `%LOCALAPPDATA%\YamiVPS`。

| 位置 | 用途 |
| --- | --- |
| `Workspace` | 主机档案、连接配置和本机业务数据。敏感记录使用 Windows 用户上下文保护 |
| `History` | 可选的加密性能历史。可选择 1、7 或 30 天。默认仅保留当前解锁会话最近约一小时的内存读数 |
| `Backups` | 本机加密配置备份。可单独选择账单，备份不含 SSH 私钥、性能历史或巡检基准 |
| `Desktop-M6` | 旧版工作区。仅在用户选择兼容迁移时作为迁移来源 |

Windows Hello 的 PIN 和生物识别由系统处理。登录所用私钥由 Windows SSH Agent 管理，应用不能从 Agent 导出私钥。配置备份不能替代密钥恢复方案。请保留独立登录方式，不要假定数据库可复制到另一台设备或另一 Windows 账户直接恢复。

## 哪些数据会离开本机

SSH 连接会向选定的主机发起认证和请求。终端输入、文件上传及监控指令会到达该主机，服务器可能记录访问活动。使用本地代理时，代理可获知连接目标。下载、另存的文件与用户导出的诊断资料需要单独保护。构建时下载的开发依赖与应用运行数据分开处理。

## 共享或清理之前

- 截图、终端输出和日志可能包含主机名、地址、用户名、指纹、命令与账单。报告问题时请使用模拟数据。
- 锁定会停止会话。锁定、卸载和删除数据具有不同效果。卸载设计保留工作区和用户密钥，正式签名卸载仍待验证。
- 先验证备用登录和备份恢复路径，再决定是否清理数据。不要单独删除数据库隔离标记。

**English summary**　Profiles, optional history and backups are stored under the current Windows account. The SSH agent holds login keys. Connections send requests to the host you select. Configuration backups exclude private keys. Protect exported data separately and use synthetic data when reporting problems.
