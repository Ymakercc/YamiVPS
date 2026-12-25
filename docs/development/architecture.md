# 代码结构

YamiVPS 是用 [Wails](https://wails.io) 构建的桌面程序。Go 后台负责连接、授权和存储，Vue 前端只负责显示。服务器上的操作由程序内置的 Python 脚本完成，通过 SSH 传入并执行，不会安装到服务器。

## 目录

| 路径 | 用途 |
| --- | --- |
| [cmd/yamivps](../../cmd/yamivps) | 桌面入口、会话、授权和业务逻辑 |
| [cmd/yamivps/scripts](../../cmd/yamivps/scripts) | 在服务器上运行的脚本 |
| [frontend](../../frontend) | Vue 界面 |
| [internal](../../internal) | SSH、终端、存储、监控、账单和文件传输模块 |
| [installer](../../installer) | 安装、升级和卸载程序 |
| [scripts](../../scripts) | 构建、测试和核对脚本 |
| [tests](../../tests) | 界面测试、服务器脚本测试和隔离环境 |

## 按功能查找

| 功能 | 代码 |
| --- | --- |
| 启动、单实例和工作区 | [桌面入口](../../cmd/yamivps/main_windows.go)、[工作区检查](../../cmd/yamivps/current_windows.go)、[本地存储](../../internal/storage)、[系统验证](../../internal/winconsent) |
| 主机、标签和连接 | [管理面板](../../frontend/ManagementPanel.vue)、[主机会话](../../frontend/ManagedSession.vue)、[标签](../../cmd/yamivps/managed_tabs_windows.go)、[SSH](../../cmd/yamivps/managed_ssh_windows.go) |
| 授权和管理员模式 | [授权规则](../../cmd/yamivps/approval_windows.go)、[管理员模式](../../cmd/yamivps/admin_windows.go)、[系统窗口](../../cmd/yamivps/managed_prompt_windows.go) |
| 终端 | [界面](../../frontend/ShellDesk.vue)、[后台](../../cmd/yamivps/shell_windows.go) |
| 监控、历史和告警 | [监控模块](../../internal/monitoring)、[管理连接的采样](../../cmd/yamivps/host_monitor_windows.go)、[历史界面](../../frontend/Performance.vue) |
| 文件 | [界面](../../frontend/FileDesk.vue)、[后台](../../cmd/yamivps/host_files_windows.go)、[传输](../../cmd/yamivps/desk_transport_windows.go)、[读写脚本](../../cmd/yamivps/scripts/host_files.py)、[隔离与整理脚本](../../cmd/yamivps/scripts/managed_files.py) |
| 服务、进程和容器 | [界面](../../frontend/OpsDesk.vue)、[后台](../../cmd/yamivps/ops_windows.go)、[脚本](../../cmd/yamivps/scripts/managed_ops.py) |
| Compose 项目 | [界面](../../frontend/ComposeDesk.vue)、[后台](../../cmd/yamivps/compose_windows.go)、[脚本](../../cmd/yamivps/scripts/compose_projects.py) |
| Docker 部署 | [界面](../../frontend/DeployDesk.vue)、[后台](../../cmd/yamivps/deploy_windows.go)、[脚本](../../cmd/yamivps/scripts/docker_deploy.py) |
| Nginx 站点 | [界面](../../frontend/SiteConfig.vue)、[后台](../../cmd/yamivps/site_windows.go)、[脚本](../../cmd/yamivps/scripts/nginx_sites.py) |
| 备份和导出 | [备份](../../cmd/yamivps/backup_windows.go)、[可携带备份](../../cmd/yamivps/portable_windows.go)、[设置界面](../../frontend/Preferences.vue) |

## 设计约束

修改代码前请先了解这些规则。

**授权在后台判断。** 隐藏按钮不能代替后台检查。规则只在 [approval_windows.go](../../cmd/yamivps/approval_windows.go) 中定义，未列出的操作按最高等级处理。新操作要同时加入[严格模式](../../cmd/yamivps/approval_windows_test.go)和[均衡模式](../../cmd/yamivps/balanced_windows_test.go)的测试。

**先核对身份，再使用凭据。** 首次连接和每次重连都先比对主机指纹。授权只对当时的主机有效，断线后失效，重连时不恢复。

**密码只经过系统窗口。** 登录密码和 sudo 密码不进入前端页面、日志或命令行。所有提权调用都经过 [admin_windows.go](../../cmd/yamivps/admin_windows.go) 的 `elevated`，脚本输出第一行后才发送数据。

**写入前先备份。** 文件写入依次核对版本、备份和替换。可以写入的路径只在 [host_files.py](../../cmd/yamivps/scripts/host_files.py) 中判断。

**不自动重复执行。** 超时不等于没有执行。收到不完整的结果时标为待核对，由用户检查后决定。

**保护当前连接。** 占用当前 SSH 端口的容器只能查看。sudo 会清除 `SSH_CONNECTION`，所以端口由登录 shell 作为参数传入。

**保持数据兼容。** 工作区记录不新增操作类型，否则较早的 0.9.0 构建无法打开工作区。接口和数据格式由[契约测试](../../cmd/yamivps/contract_windows_test.go)锁定。

**部署表单只创建受限的容器。** 镜像按摘要固定，端口只发布到回环地址，不接受任意 YAML、命令、宿主目录或特权配置。

## 只读远程版

`host.ps1` 加 `-RemotePreview` 会构建临时远程版，用于通过远程桌面查看。它允许屏幕共享软件看到窗口，因此不提供写入、终端和管理员模式。标准版默认阻止截屏。
