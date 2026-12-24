# 参与 YamiVPS

当前版本是 M9.0 开发预览。欢迎反馈文档错误、兼容性问题和可复现的回归。安全问题请使用[私密漏洞报告](https://github.com/Ymakercc/YamiVPS/security/advisories/new)，不要在公开讨论中复现。

## 提交前

- 说明提交号和程序内显示的版本。新功能请先开 Issue 说明用途，再开始编写。
- 只提交你有权按[项目许可](LICENSE)提供的内容。原创贡献沿用 MPL-2.0，保留[适用声明](NOTICE)。引入第三方内容时说明来源、版本、许可和所作修改，保留原声明，更新[第三方许可清单](THIRD_PARTY_NOTICES.md)。
- 提交普通问题时注明 Windows 版本、缩放比例、预期结果及实际结果。用 `192.0.2.10` 等文档示例地址和虚构主机名。不要上传个人邮箱、密钥、原始日志、真实数据或本机构建产物。
- 仅在隔离环境使用合成数据。请勿连接业务服务器或借用正在运行的测试。不要为通过检查而关闭身份、授权或签名校验。

## 本地检查

按[开发说明](CLAUDE.md)准备环境。从仓库根目录运行 `python -I .github/check_docs.py` 检查路径、链接和许可原文。使用 Python 3.11 或更高版本，新文档需先加入 Git 索引。

先提交到本地 Git，再运行 `./scripts/pipeline.ps1 -Action preview`。加 `-UI` 会运行界面测试，需要自备 Playwright。核对输出目录的清单、许可文件和源码提交地址。若依赖版本改变，先对照上游核实许可变动，再调整副本和校验摘要。

## Contributing in English

The current version is the M9.0 development preview. Open an issue before starting a new feature. Include a commit ID and a minimal reproduction with synthetic data. Submit original contributions under MPL-2.0 and retain third-party notices. Document the source, version and license of new dependencies. Follow the [security policy](SECURITY.md) for private reports.
