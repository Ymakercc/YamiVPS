# 数据与隐私

[项目首页](README.md) · [安全反馈](SECURITY.md)

本文说明 Windows 版 1.0 的存储与连接边界。当前仍在发布前验证阶段。

## 本机保存什么

1.0 使用当前用户的 `%LOCALAPPDATA%\YamiVPS\Stable` 目录。首次启动时，如果这里没有已有数据，工作区将为空。旧测试版的 Workspace、History 和 Backups 留在原位置，安装和启动不会自动导入。Stable 不可用时，程序会停止打开工作区，不会改用旧目录。

| 位置 | 用途 |
| --- | --- |
| `Workspace` | 主机档案、连接配置和本机业务数据。敏感记录使用 Windows 用户上下文保护 |
| `History` | 可选的加密性能历史。可选择 1、7 或 30 天。默认仅保留当前解锁会话最近约一小时的内存读数 |
| `Backups` | 本机加密配置备份。手动归档的待核实操作另存为当前 Windows 用户加密的 `.yva` 文件，保留原操作、主机标识、目标、时间、校验信息和未知状态。归档不等于执行成功，不随普通历史自动清理，也不随配置备份恢复。可单独选择账单，备份不含 SSH 私钥、性能历史或巡检基准 |

M6 工作区仍位于 `%LOCALAPPDATA%\YamiVPS\Desktop-M6`。需要迁移时，先退出旧版，再在空工作区中手动预览并确认。此入口不导入 RC 测试版资料。

Windows Hello 的 PIN 和生物识别由系统处理。登录所用私钥由 Windows SSH Agent 管理，应用不能从 Agent 导出私钥。配置备份不能替代密钥恢复方案。请保留独立登录方式，不要假定数据库可复制到另一台设备或另一 Windows 账户直接恢复。

## 哪些数据会离开本机

SSH 连接会向选定的主机发起认证和请求。终端输入、文件上传及监控指令会到达该主机，服务器可能记录访问活动。使用本地代理时，代理可获知连接目标。下载、另存的文件与用户导出的诊断资料需要单独保护。构建时下载的开发依赖与应用运行数据分开处理。

## 共享或清理之前

- 截图、终端输出和日志可能包含主机名、地址、用户名、指纹、命令与账单。报告问题时请使用模拟数据。
- 锁定会停止会话。锁定、卸载和删除数据具有不同效果。卸载设计保留工作区和用户密钥，正式签名卸载仍待验证。
- 如需卸载并同时清理受管维护副本，请打开安装当前版本时使用的原始安装包。只有安装包、签名和已安装内容均通过核对时才会显示维护页。取消不会卸载。原始安装包由你保管。
- 从 Windows「已安装的应用」卸载时，运行中的维护副本和当前账户加密的清理凭据可能留在 `%LOCALAPPDATA%\Programs`。后续完成安装或启动系统维护时会尝试核验清理。若不再安装或核验失败，这些文件会保留。请勿批量删除 Programs 目录。
- 先验证备用登录和备份恢复路径，再决定是否清理数据。不要单独删除数据库隔离标记。

**English summary**　Profiles, optional history and backups use the separate `%LOCALAPPDATA%\YamiVPS\Stable` directory. Preview data stays in place. For removal without a running maintenance copy, reopen the exact original signed installer. Windows uninstall may leave a verified maintenance copy pending later cleanup. The SSH agent holds login keys. Connections send requests to the host you select. Configuration backups exclude private keys. Protect exported data separately and use synthetic data when reporting problems.
