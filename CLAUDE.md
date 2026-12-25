# CLAUDE.md

给在本仓库工作的 AI 编程助手的说明。YamiVPS 是管理 Linux VPS 的 Windows 桌面程序，使用 Go、Wails 和 Vue。请用简体中文与维护者沟通。

开始前先读[代码结构与设计约束](docs/development/architecture.md)、[构建](docs/development/build.md)和[测试](docs/development/testing.md)。

## 需要先取得维护者同意

- 合并到 main，发布安装包或版本
- 新增功能，改变授权规则、数据位置或架构
- 增加第三方依赖

## 不要做

- 不连接已保存的服务器，不读取真实密钥、密码或用户档案
- 不修改服务器、Windows 服务或系统安全设置，不结束正在运行的 YamiVPS
- 不提交凭据、真实地址、终端内容或原始日志
- 不为通过测试而放宽身份、授权或签名检查

## 约定

- 大多数 Go 文件只能在 Windows 上编译。在 Linux 上可以用 `GOOS=windows CGO_ENABLED=0 go vet -tags production ./cmd/yamivps` 检查，需要先构建前端并复制到 `cmd/yamivps/web/dist`。
- 会使用 root 或真实 Docker、Nginx、sudo 的测试，只在一次性环境中运行。
- 报告结果时，区分已验证的事实、推断和尚未验证的内容。没有在真实 Windows 或服务器上测过的功能要写明。
- 代码和测试中的 M73、M87 等是内部通道名称。面向用户的文案使用版本号，例如 0.9.0。
- 使用指南按功能写在 `docs/guides`，不要为每个阶段新建文档。版本变化写进 [CHANGELOG.md](CHANGELOG.md)。
