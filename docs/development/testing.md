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

| 内容 | 状态 |
| --- | --- |
| 0.9.0 首个测试构建（[`7513c8f`](https://github.com/Ymakercc/YamiVPS/commit/7513c8f2be1b41d2e6e3b2255082a9c537db4b07)） | 已在 Windows 11 x64 上构建，222 项自动测试通过，10 项因缺少测试环境跳过 |
| 之后的改动，包括文件、Docker、Compose、Nginx、sudo 密码、历史告警和可携带备份 | 只在 Linux 上测试过。服务器脚本使用真实的 Nginx、Docker Compose 和 sudo。Windows 部分在 Wine 中运行，218 项通过，10 项跳过，11 项失败，这 11 项在改动前同样失败 |
| Windows Hello、真实服务器和长时间运行 | 0.9.0 尚未验证 |
| ARM64 服务器 | 尚未验证 |
| 安装包 | 安装、升级、回退和卸载逻辑在 Wine 中测试过，安装窗口和签名尚未验证 |
