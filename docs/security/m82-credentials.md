# M8.2 凭据库与 Windows Hello 硬件密钥研究

本轮只查阅公开规范、核对既有验证结果并查询系统接口版本。未访问密码库、读取 SSH Agent、创建凭据或调用硬件密钥。没有启用密码保存。

## 当前结论

- 普通账户继续手动输入一次性使用的登录密码，或选择已配置的 Agent 密钥。root 继续逐次确认。任何方案不可用时都禁止静默保存、改用其他凭据或自动重试。
- 本机 Windows 的 [WebAuthNGetApiVersionNumber](https://learn.microsoft.com/en-us/windows/win32/api/webauthn/nf-webauthn-webauthngetapiversionnumber) 返回 9。该值说明平台 API 版本。尚未验证本机具体凭据能否使用 PRF、是否硬件绑定、是否允许备份以及是否逐次要求本人确认。
- M8.0 的临时 TPM 试验在创建进程原句柄上出现静默解封，另一进程重新打开后拒绝。缓存范围与原因未确定。不能把第二次拒绝计入逐次解密保护已通过。详见[前轮记录](m81-storage-research.md)。

## 凭据保存与登录签名分开评估

| 候选 | 能回答的问题 | 项目决策 |
|---|---|---|
| Windows 凭据管理器、Credential Locker | [CredReadW](https://learn.microsoft.com/en-us/windows/win32/api/wincred/nf-wincred-credreadw) 读取与当前令牌登录会话关联的凭据集。应用 [Credential Locker](https://learn.microsoft.com/en-us/windows/apps/develop/security/credential-locker) 存在随 Microsoft 账户漫游的情形。 | 这些接口本身无法证明本产品要求的逐次授权和仅限本机。暂不采用。 |
| 设备密钥封装加密库 | 普通 [DPAPI](https://learn.microsoft.com/en-us/windows/win32/api/dpapi/nf-dpapi-cryptprotectdata) 适用于当前用户本地保护。要达到逐次本人授权目标，还需由密钥提供方限制每次解封。 | 继续隔离验证，必须覆盖创建后原句柄、同进程重开、并发、跨进程、锁屏恢复、撤销和失败后的行为。 |
| Windows Hello 直接作为登录签名器 | 微软的 [Windows Hello 密钥文档](https://learn.microsoft.com/en-us/windows/apps/develop/security/windows-hello) 说明可存在软件保护密钥，并区分签名、密钥证明和设备绑定。 | 可单独评估 SSH 公钥签名兼容性。先核实密钥证明、SSH 算法协商、签名格式和每次操作的授权。签名结果不用于解密密码。 |
| 原生 WebAuthn PRF | [W3C PRF 扩展](https://www.w3.org/TR/webauthn-3/#prf-extension) 可用于在客户端获得密钥材料。[微软原生头文件](https://github.com/microsoft/webauthn/blob/master/webauthn.h) 包含有关结构。 | 建议下一轮优先做独立原型。必须明确本地原生应用可用的 RP 身份和调用边界，逐个核验凭据能力与备份属性。无法证明设备绑定则保持关闭。 |

## 未来原型的最低验收条件

1. 仅使用随机测试值。分开记录内置平台验证器和外接验证器结果。验证注册和再次取用的扩展返回值，校验挑战、RP、凭据、用户验证标志、设备证明及[可备份状态](https://www.w3.org/TR/webauthn-3/#sctn-credential-backup)。拒绝未知或可同步的凭据。仅显示系统验证界面不足以通过。
2. 密钥只在本机原生后端的单次操作中使用。采用已审查的库完成逐条认证加密，绑定主机密钥、端口、用户、路径类型和记录版本。WebView、日志、诊断、导出与历史备份不得获得密钥材料或密码。验证时继续区分 SSH 主机信任、应用解锁和凭据使用。
3. 取消、错误账户、缺少扩展、验证器移除、超时、锁定或主机指纹变化必须使本次授权作废。重开应用及跨进程重复使用不能静默获取登录密码。更换设备、重置 Hello 或丢失验证器后只允许用户通过已有备用登录方式重新绑定。
4. 如果操作系统或提供方不能保证关键限制，继续保留手动输入。硬件保护也无法阻止已控制应用进程的攻击者在合法解密后读取明文。以上均是待批准的验证设计，没有进入本版运行路径。
