# 参与 YamiVPS

1.0 RC1 已冻结功能。欢迎反馈文档错误、兼容性问题和可复现的回归。第一版计划开源，许可证待定，暂缓提交第三方代码和素材。安全问题请走[私密反馈流程](SECURITY.md)。

## 普通问题

先检查提交号和分支。报告 Windows 版本、缩放比例、最小复现步骤、预期结果及实际结果。请用 `192.0.2.10` 等文档示例地址和虚构主机名，不要附上原始日志、数据库或密钥。默认分支可能仍为旧版，请明确说明正在测试 `release/1.0-rc1`。

## 本地复核

- 从[构建说明](docs/development/build.md)准备隔离环境。缓存齐备后可运行 `./scripts/pipeline.ps1 -Action current -Offline -UI`。
- 仅检查文档时，在仓库根目录运行 `python .github/check_docs.py`。使用 Python 3.11 或更高版本，新文档需先加入 Git 索引。
- 仅使用合成数据和隔离测试端点。提交前核对暂存文件与作者邮箱。请勿提交工作区、备份、下载文件或本机构建产物。

**English**　RC1 is feature-frozen. Documentation feedback and reproducible bug reports are welcome. Please hold third-party code and assets until the license is decided. Use synthetic data and follow the [private reporting procedure](SECURITY.md) for security issues.
