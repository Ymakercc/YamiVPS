# RC1 安全边界

> 当前 M9.0 还需核对[安全模式](../guides/m90.md)、[连接与权限](../guides/m872.md)、[卷初始化](../guides/m88.md)及[中断测试范围](../development/M8.8.1-validation.md)。下方保留 RC1 的安全策略和验证入口。

[安全反馈](../../SECURITY.md) · [数据与隐私](../../PRIVACY.md) · [文档目录](../README.md)

| 场景 | 预期行为 | 仍需用户控制 |
| --- | --- | --- |
| 工作区 | Windows Hello 取消后保持锁定。锁定断开会话并撤销临时授权 | 使用独立的 Windows 账户，保护本机和系统 Agent |
| 身份 | 日常与交互终端分离账户及密钥，拒绝 root 账户 | 在服务器限制权限。其他用户名也可能拥有高权限 |
| 主机信任 | 指纹冲突使关联的待确认请求失效 | 通过独立渠道重新核对指纹，不盲目接受变更 |
| 连接恢复 | 在策略允许时按原路径恢复监控，写入操作不会自动重放 | 检查远端实际执行结果，尤其是中途断开的写入 |
| 安装与恢复 | 未签名安装被阻止。证据异常时保留事务或隔离资料 | 保留完整数据与备用登录方式，不手动覆盖数据库 |

## 1.0 安全修订的复核入口

| 核对项目 | 实现 | 验证 |
| --- | --- | --- |
| 中断后的待核实记录 | [归档逻辑](../../cmd/yamivps/archive_windows.go) | [归档测试](../../cmd/yamivps/archive_windows_test.go) |
| 本机文件访问与身份 | [存储访问控制](../../internal/storage/access_windows.go) | [权限测试](../../internal/storage/access_windows_test.go) |
| 工作区隔离与互斥 | [桌面入口](../../cmd/yamivps/current_windows.go) | [工作区测试](../../cmd/yamivps/current_windows_test.go) |
| 安装包维护与清理 | [维护程序](../../installer/current/Product.cs) | [隔离测试](../../installer/current/Tests.cs) |

[开发构建指南](../development/build.md)列出了离线验证方式。签名安装、真实设备兼容性与长时间运行需要另行验证。

## 复核记录

- [SSH、Agent、授权和存储模块](../development/M7.2.md)
- [可信时间戳与发布者校验](../development/M7.5-Timestamp.md)
- [升级中断和备份回读](../development/M7.5-RecoveryFix.md)
- [RC1 指纹、升级回退和续传复验](../development/RC1-Recovery.md)

以上记录覆盖对应阶段的测试范围。正式签名包、跨设备行为、极端断电和最终版本长稳均不能由本机模拟结果代替。
