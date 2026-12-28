# KuBuddy Go SDK

## v0.10.1 · 2026-12-27

Go 模块路径变更，调用方需更新导入并重新编译。首发配套 [v0.6.1 的源码](https://github.com/tuxbuddy/ku-service/tree/bff2fa10f3f9571ea06f5075d4b9657e3b13113e)。当前请使用 [KuBuddy 服务端 v0.6.2](https://github.com/tuxbuddy/ku-service/releases/tag/v0.6.2) 和同版控制台，SDK 版本不变。

- 更新模块和所有导入到 `github.com/tuxbuddy/ku-sdk/go`。使用 `go get github.com/tuxbuddy/ku-sdk/go@v0.10.1` 并重新构建调用方。
- 默认 User-Agent 为 `ku-sdk-go/0.10.1`，MCP 客户端名称为 `ku-sdk`。
- REST、权限、登录回调与配置统一使用 KuBuddy API 组。MFA 挑战使用 `ErrMFARequired` 与 `MFARequiredError`，登录结果只包含已签发会话相关字段。
- 观察策略只接受显式授权数组。每个条目的 `scope.resources` 必须列出 `deployments`，其余按需授权。重新签发并挂载每个调用方的 `client.json`。
- 工作负载树和事件按 Deployment UID 绑定。Pod、事件缺失归属标识时返回错误。授权不足时不会切换到普通机器凭据。
- [服务接入指南](https://github.com/tuxbuddy/ku-sdk/blob/go/v0.10.1/go/SERVICE_INTEGRATION.md)提供查询、工作负载核对、轮换凭据和审批计划示例。
- 移除 `Reader.ListDeployments` 的单容器投影。清单改用 `ListDeploymentSummaries`，精确核对使用 `GetDeployment`。
- 新增 `Logout`、`UpdatePassword` 和 `ResetUserPassword`。仅接受用户会话，密码通过 JSON 请求体传递。登录响应缺少会话令牌或令牌 ID 时会返回错误。
