# 测试

所有测试都使用合成数据，默认不连接服务器，也不读取系统中的密钥。

## 运行测试

| 内容 | 命令 |
| --- | --- |
| 全部自动测试并构建 | 双击 [test-preview.cmd](../../scripts/test-preview.cmd) |
| 界面测试 | `./scripts/pipeline.ps1 -Action preview -UI`，需要自备 Playwright |
| 服务器脚本 | 在 Linux 上运行 `python3 tests/<名称>.py` |
| 文档链接 | `python -I .github/check_docs.py` |

以下测试会使用 root 权限或真实的 Nginx、Docker 和 sudo，只能在一次性环境中运行：[nginx_sites.py](../../tests/nginx_sites.py)、[compose_projects.py](../../tests/compose_projects.py)、[sudo_input.py](../../tests/sudo_input.py)，以及以 root 身份运行的 [host_files.py](../../tests/host_files.py)。

拉取请求会在 GitHub 上自动运行 [Windows 和 Linux 检查](../../.github/workflows/checks.yml)。

## 测试状态

最近一次 Windows 测试在 2026-12-25 进行，环境为 Windows 11 x64，提交为 [`8309e81`](https://github.com/Ymakercc/YamiVPS/commit/8309e811da66cfb83801a86047d01e12837f124a)。

| 内容 | 状态 |
| --- | --- |
| 下载、构建和启动 | 通过。启动检查只打开隐藏的锁定窗口 |
| Go 自动测试 | 245 项通过，0 项失败，11 项因需要 Linux 测试环境、SSH Agent 或真实主机而跳过 |
| 界面测试 | 3 套测试在 13 种窗口和缩放组合下全部通过，后台为模拟数据 |
| 服务器脚本 | 在一次性的 Linux 环境中用真实的 Nginx、Docker Compose 和 sudo 测试通过 |
| 完整构建流程 `pipeline.ps1 -Action preview` | 该提交在核对产物时失败，原因是核对脚本漏列了一个界面测试文件 |
| 安装包 | 安装、升级、回退和卸载逻辑只用替代环境测试过，没有实际安装。签名尚未验证 |
| Windows Hello、真实服务器和长时间运行 | 尚未验证 |
| ARM64 服务器 | 尚未验证 |
