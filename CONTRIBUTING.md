# 参与贡献

欢迎报告问题、改进文档和提交代码。Issues and pull requests in English are welcome too.

## 报告问题

用[问题模板](https://github.com/Ymakercc/YamiVPS/issues/new/choose)说明版本、复现步骤和结果。请用 `192.0.2.10` 这样的示例地址，不要上传真实地址、密钥、完整日志或数据库。

安全漏洞请[私密报告](SECURITY.md)，不要公开发布。

## 提交代码

1. 新功能、授权规则和依赖的改动，请先开 Issue 讨论。
2. 从 main 创建分支，阅读[设计约束](docs/development/architecture.md#设计约束)。
3. 按[构建说明](docs/development/build.md)准备环境，并为改动补上[测试](docs/development/testing.md)。
4. 发起拉取请求，写明改了什么、怎样验证，以及哪些没有测过。

请只使用合成数据和一次性测试环境。不要为通过测试而放宽身份、授权或签名检查。

## 许可

提交的内容按 [MPL-2.0](LICENSE) 提供。引入第三方代码时，请注明来源、版本和许可，并更新[第三方许可](THIRD_PARTY_NOTICES.md)。
