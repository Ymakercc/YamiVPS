# ![YamiVPS](docs/images/yamivps.svg)

> **M9.0 开发预览 · Windows 11 x64 · 尚未正式签名**
>
> [开发交接与构建](CLAUDE.md) · [安全模式](docs/guides/m90.md) · [M8.8.1 隔离验收记录](docs/development/M8.8.1-validation.md) · [Docker 部署](docs/guides/m88.md)
>
> 本分支包含多标签管理、可视化 sudo、文件恢复、Nginx 站点编辑和 Docker 部署。M8.8.1 修复了新卷默认用户无法写入的问题。首次准备辅助镜像须单独确认。真人桌面验收仍待完成。下方的 RC1 介绍和截图保留供对照。

**在 Windows 桌面管理 Linux VPS。** 从全部主机中找到异常服务器，回看告警时的性能曲线，再打开日志、SSH 终端或 SFTP 目录。

[English](README_EN.md) · [首次连接](docs/guides/first-connection.md) · [构建指南](docs/development/build.md) · [安全](SECURITY.md) · [隐私](PRIVACY.md) · [更新记录](CHANGELOG.md)

> **1.0 RC1 安全修订 · Windows 11 x64 · 简体中文**
>
> 首次打开工作区为空时，请先核对[数据位置与迁移方式](PRIVACY.md)。旧预览版的数据仍在原目录。维护安装时，请保留当初使用的原始安装包。详见[本次修订](CHANGELOG.md)。
>
> 此分支提供候选版源码，供隔离验证。尚无正式签名安装包。安装向导会拒绝未签名文件，请保留系统安全保护。第一版原创源码采用 [MPL-2.0](LICENSE)。

![单机概览中的监控曲线、只读会话和快捷操作](docs/images/overview.png)

| [全部主机](docs/images/fleet.png) | [历史分析](docs/images/performance.png) |
| --- | --- |
| [![按异常优先显示主机状态](docs/images/fleet.png)](docs/images/fleet.png) | [![查看 CPU 走势和观测缺口](docs/images/performance.png)](docs/images/performance.png) |
| 区分在线、待重连和数据过期 | 查看告警前后的负载与采样缺口 |

截图取自 M6.5 界面测试，使用模拟主机和读数。RC1 的版本标识和部分交互已有变化。

## 从告警到排查

| 任务 | 操作 |
| --- | --- |
| 找到需要处理的主机 | 在「全部主机」按异常优先排序。最多保存 200 个档案，同时保留 5 个会话。 |
| 判断内存压力 | 打开内存诊断，对照可用内存、换页速度和内存压力。Swap 占用高本身不足以判断故障。 |
| 回看异常 | 从事件中心定位监控曲线。锁定工作区会中断监控，观测空白不等于服务器停机。 |
| 管理服务与文件 | 通过快捷工具查看进程、服务、容器和日志，或进入 SFTP 浏览、编辑和传输文件。 |
| 核对续费信息 | 在本机按币种管理费用和到期提醒。应用不会代扣或续费。 |

按 <kbd>Ctrl</kbd> + <kbd>K</kbd> 搜索主机、命令和设置。

## 开始验证

1. 在干净的 Windows 11 x64 测试环境中按[构建指南](docs/development/build.md)准备 Git、PowerShell、Go、Node.js 和 WebView2。
2. 在本分支仓库根目录执行下方命令。成功后到终端打印的输出目录核对 `manifest.json` 和 `YamiVPS.exe`。
3. 仅在受控环境中使用测试账户。按[首次连接指南](docs/guides/first-connection.md)解锁并核对主机指纹，先验证只读监控。

```powershell
./scripts/pipeline.ps1 -Action current
```

若测试因 Windows 临时目录使用短路径而失败，请按[路径检查说明](docs/development/build.md)核对本次构建环境。

**权限边界**　日常监控与交互终端使用不同的普通账户和密钥。客户端只读限制不能收回远端账户本身的权限。锁定后会断开会话，已提交给服务器的任务可能继续执行。

## 深入阅读

[文档与目录索引](docs/README.md) · [安全边界](docs/security/README.md) · [贡献与反馈](CONTRIBUTING.md) · [历史设计和验收记录](docs/archive/README.md)

## 开源与分发

本项目的原创源码及原创文档按 [Mozilla Public License 2.0](LICENSE) 提供，范围见 [NOTICE](NOTICE)。可以使用、修改和商用。对外分发可执行程序时，请告知接收者如何获取对应版本受许可的源码，包括已分发的修改。保留原有许可和署名，独立第三方组件遵循各自条款。

[第三方许可](THIRD_PARTY_NOTICES.md) · [名称与标志](BRANDING.md) · [私密报告漏洞](https://github.com/Ymakercc/YamiVPS/security/advisories/new)
