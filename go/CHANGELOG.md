# KuBuddy Go SDK

## v0.11.1 · 2027-01-02

- 适配 OeKit Kitex v0.18 的 import 路径调整：`github.com/oekit/kitex/nns/kitex` → `github.com/oekit/kitex/nns`，并升级依赖到最新版本。API、协议与凭据结构不变；调用方执行 `go get github.com/tuxbuddy/kubuddy-sdk/go@v0.11.1`。

## v0.11.0 · 2027-01-02

- 观察凭据支持 `configmaps` 资源与 `configMaps` 名称白名单：`kubuddy-observer issue/verify` 按 `resources` 与 `configMaps` 同时出现或缺省校验，不写 `configmaps` 的旧 scope 行为不变。
- `rpc.DeploymentObserver` 新增 `GetLiveDeployment(ctx, name)` 与 `GetConfigMap(ctx, name)`。两者直接向 apiserver 读取（不读同步缓存），校验 cluster/namespace/name/UID/resourceVersion 后返回受控视图；Deployment 只保留目标容器镜像与 imagePullSecrets 名称，ConfigMap 的 data 原样返回。`ObserverConfig.Scope.ConfigMaps` 可选在本地再固定可读取的 ConfigMap 名称。
- 默认 User-Agent 改为 `kubuddy-sdk-go/0.11.0`。与 [KuBuddy v0.10.0](https://github.com/tuxbuddy/kubuddy-service/releases/tag/v0.10.0) 配套。RPC 发现名、API 组与凭据结构不变，未声明 configmaps 的旧观察策略和调用方无需改动。

## v0.10.2 · 2026-12-29

- 恢复 `github.com/tuxbuddy/kubuddy-sdk/go` 模块路径。更新全部导入后执行 `go get github.com/tuxbuddy/kubuddy-sdk/go@v0.10.2`、`go mod tidy` 和 `go test ./...`。不要把两个路径下的 Go 类型混用。
- 旧项目可继续固定 `github.com/tuxbuddy/ku-sdk/go@v0.10.1`，保留旧的 `go.sum`。旧路径不要使用 `@latest`。回切时还原旧导入、`go.mod` 和 `go.sum`。
- 默认 User-Agent 改为 `kubuddy-sdk-go/0.10.2`，MCP 客户端名称改为 `kubuddy-sdk`。按名称过滤的网关升级时需同时接受新旧值。
- 与 [KuBuddy v0.6.6](https://github.com/tuxbuddy/kubuddy-service/releases/tag/v0.6.6) 配套。RPC 发现名 `kubuddy-rpc`、API 组、凭据结构和权限范围保持不变。仅切换模块路径无需轮换凭据。

## v0.10.1 · 2026-12-27

Go 模块路径变更，调用方需更新导入并重新编译。首发配套 [v0.6.1 的源码](https://github.com/tuxbuddy/kubuddy-service/tree/bff2fa10f3f9571ea06f5075d4b9657e3b13113e)。当时配套 [KuBuddy 服务端 v0.6.2](https://github.com/tuxbuddy/kubuddy-service/releases/tag/v0.6.2) 和同版控制台，SDK 版本不变。

- 更新模块和所有导入到 `github.com/tuxbuddy/ku-sdk/go`。使用 `go get github.com/tuxbuddy/ku-sdk/go@v0.10.1` 并重新构建调用方。
- 默认 User-Agent 为 `ku-sdk-go/0.10.1`，MCP 客户端名称为 `ku-sdk`。
- REST、权限、登录回调与配置统一使用 KuBuddy API 组。MFA 挑战使用 `ErrMFARequired` 与 `MFARequiredError`，登录结果只包含已签发会话相关字段。
- 观察策略只接受显式授权数组。每个条目的 `scope.resources` 必须列出 `deployments`，其余按需授权。重新签发并挂载每个调用方的 `client.json`。
- 工作负载树和事件按 Deployment UID 绑定。Pod、事件缺失归属标识时返回错误。授权不足时不会切换到普通机器凭据。
- [服务接入指南](https://github.com/tuxbuddy/kubuddy-sdk/blob/go/v0.10.1/go/SERVICE_INTEGRATION.md)提供查询、工作负载核对、轮换凭据和审批计划示例。
- 移除 `Reader.ListDeployments` 的单容器投影。清单改用 `ListDeploymentSummaries`，精确核对使用 `GetDeployment`。
- 新增 `Logout`、`UpdatePassword` 和 `ResetUserPassword`。仅接受用户会话，密码通过 JSON 请求体传递。登录响应缺少会话令牌或令牌 ID 时会返回错误。
