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

以下结果来自两次测试，日期都是 2026-12-25：一台 Windows 11 x64 电脑，提交为 [`8309e81`](https://github.com/Ymakercc/YamiVPS/commit/8309e811da66cfb83801a86047d01e12837f124a)；之后的修复在 GitHub Actions 上测试，提交为 [`9f43a63`](https://github.com/Ymakercc/YamiVPS/commit/9f43a63a523419bcb7bd291f5c678de3a381795e)。

| 内容 | 状态 |
| --- | --- |
| 下载、构建和启动 | 通过。启动检查只打开隐藏的锁定窗口 |
| Go 自动测试 | 两次都没有失败：电脑上 245 项通过、11 项跳过，GitHub Actions 上 247 项通过、10 项跳过。跳过的测试需要 Linux 测试环境、SSH Agent 或真实主机等条件 |
| 界面测试 | 3 套测试在 13 种窗口和缩放组合下全部通过，后台为模拟数据 |
| 服务器脚本 | 在一次性的 Linux 环境中用真实的 Nginx、Docker Compose 和 sudo 测试通过 |
| 完整构建流程 `pipeline.ps1 -Action preview` | `9f43a63` 在 GitHub Actions 上通过。`8309e81` 因核对脚本漏列一个界面测试文件而失败，已修复。加 `-UI` 的完整流程尚未重跑 |
| 安装包 | 安装、升级、回退和卸载的自动测试在 GitHub Actions 的 Windows 上通过。没有用安装包实际安装过，签名尚未验证 |
| Windows Hello、真实服务器和长时间运行 | 尚未验证 |
| ARM64 服务器 | 尚未验证 |
