# 数据与隐私

YamiVPS 没有云端账号，不收集使用数据，也不上传你的主机信息。数据只保存在你的电脑和你连接的服务器上。

## 保存在本机的数据

0.9.0 预览版使用 `%LOCALAPPDATA%\YamiVPS\Preview-M90`，敏感内容用当前 Windows 账户加密。

| 内容 | 说明 |
| --- | --- |
| 主机信息 | 地址、用户名、登录公钥指纹、主机公钥、快捷命令和账单 |
| 操作记录 | 时间、操作类型和结果。不含文件内容、命令和日志正文 |
| 性能历史 | 在「历史设置」中开启后才长期保存 |
| 备份 | 见[备份与换电脑](docs/guides/backup.md)，不含密码和私钥 |

登录密码不保存。私钥由 Windows SSH Agent 管理，Windows Hello 的 PIN 和生物识别由系统处理，YamiVPS 都无法读取。

## 只在内存中的数据

- sudo 密码只在管理员授权期间保留。
- 终端输出、文件预览和日志正文不写入本机记录。
- 均衡模式锁定界面后，主机信息、会话密钥、监控历史和每个终端最近 1 MiB 的输出仍在内存中。点「断开全部并锁定」、使用严格模式或让电脑睡眠时会清除。

操作系统的内存转储、剪贴板和输入法可能保留副本，程序无法保证完全清除。

## 保存在服务器上的数据

- 覆盖文件前的[历史版本](docs/guides/files.md#历史版本)，可能含有密码等内容。
- 移入隔离区的文件，以及中断上传留下的分片。
- 部署 Docker 时创建的容器和数据卷，带有项目名和操作标识。

锁定、卸载或在本机移除主机时，这些数据不会一起删除。

## 会联系谁

- 你选择的服务器。密码、终端输入和上传的文件会发送给它，它可能记录你的访问。
- 你设置的本机代理，它能知道连接目标。
- Docker Hub 等镜像仓库，由服务器在你确认拉取镜像后访问。

## 分享之前

截图、日志和终端内容可能含有地址、用户名和指纹，报告问题时请使用模拟数据。可携带备份含有主机地址和用户名，请与口令分开保管。

**In English**: YamiVPS has no cloud account and collects no usage data. Host details stay encrypted under your Windows account in `%LOCALAPPDATA%\YamiVPS\Preview-M90`. Login passwords are never saved, and private keys stay in the Windows SSH Agent. File versions and Docker resources that you create remain on your server.
