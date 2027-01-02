# KuBuddy Go SDK

模块路径：`github.com/tuxbuddy/kubuddy-sdk/go`（tag 前缀 `go/vX.Y.Z`）。
本包是 [kubuddy-sdk](../README.md) 多语言仓的 Go 实现；共享契约在 [`../spec/`](../spec/README.md)。

**服务间接入**请先看 [Go 服务接入 KuBuddy](SERVICE_INTEGRATION.md)，包含按服务分配和轮换观察凭据、直接使用 NNS、类型化读取、状态判定和 [版本与迁移说明](CHANGELOG.md)。

## 安装

```bash
go get github.com/tuxbuddy/kubuddy-sdk/go@v0.11.1
```

要求 Go ≥ `go.mod` 的 go 指令（当前 1.26.0）。根包 `kubuddy` 与 `mcp` 包只依赖标准库与
零三方依赖的 `github.com/oekit/pkg`；只有 `rpc` 包引入 Kitex / oekit NNS 依赖。具体依赖版本见 [go.mod](go.mod)。

## 三个对接面 + 运维面

| 包 | 导入路径 | 对接面 | 鉴权 |
| --- | --- | --- | --- |
| `kubuddy` | `github.com/tuxbuddy/kubuddy-sdk/go` | REST 主端口（9090）`/api/**`、`/k8s-api/**` | `<AK>.<SK>` 只读（需服务端 `AUTH_ACCEPT_ACCESS_KEY=1`）或人类 JWT |
| `mcp` | `github.com/tuxbuddy/kubuddy-sdk/go/mcp` | MCP `POST /mcp`（同 9090） | 只认 `<AK>.<SK>`（JWT 一律 401） |
| `rpc` | `github.com/tuxbuddy/kubuddy-sdk/go/rpc` | Kitex 只读 RPC（9091，NNS 发现名 `kubuddy-rpc`） | metadata `x-kubuddy-access-key` = `<AK>.<SK>` |
| `kubuddy`（Ops） | 同上（`WithOpsBaseURL`） | 19095 `/audit/events` `/healthz` `/readyz` `/metrics` | 审计同 Bearer；探针 / 指标匿名 |

已封装的类型化能力：
- 集群：`ListClusters` / `GetCluster`；选择器 `SelectClusters` / `SelectNamespaces`
- 集群缓存：`ListCachedObjects` / `ListCachedResources` / `ClusterCacheStatus` /
  `NodeSummary` / `CacheDataCount` / `Search`
- 变更计划：`ListChangePlans` / `GetChangePlan` / `ApproveChangePlan` / `RejectChangePlan` /
  `RollbackChangePlan` / `DeleteChangePlan`
- 登录：`Login`（Base64 口令换 JWT，匿名端点不发已配置机器凭据）
- 运维：`ListAuditEvents` / `IterAuditEvents` / `Health` / `Ready` / `Metrics`
- MCP：`Initialize` / `ListTools` / `CallTool` / `CallToolJSON` / `Ping`
- RPC 提供五个类型化只读方法、分页迭代、按范围核对部署及底层 Kitex 别名。
- `ListDeploymentSummaries` 按集群 UID 读取有效的 Deployment，可在本地按命名空间过滤。每项保留全部容器的名称和镜像。单目标使用 `GetDeployment` 指定命名空间、名称与容器。
- 完整目录收录 184 条路由。其他 HTTP 接口可用 `Do`、`DoOps` 或 `DoEnvelope` 调用。

## REST 快速开始

```go
import "github.com/tuxbuddy/kubuddy-sdk/go"

cli, err := kubuddy.NewClient(
    kubuddy.WithBaseURL("http://kubuddy.kubuddy.svc:9090"),
    kubuddy.WithAccessKey(os.Getenv("KUBUDDY_AK"), os.Getenv("KUBUDDY_SK")),
    kubuddy.WithOpsBaseURL("http://kubuddy.kubuddy.svc:19095"),
)
if err != nil {
    return err
}
ctx := kubuddy.WithRequestID(ctx, "req-123") // 可选：请求带 Kb-Request-Id，服务端原样回显

page, err := cli.ListClusters(ctx, kubuddy.ClusterListQuery{PageNum: 1, PageSize: 50, HealthStatus: "ready"})
cl, err := cli.GetCluster(ctx, uid)
objects, err := cli.ListCachedObjects(ctx, kubuddy.ClusterCacheQuery{
    APIGroup: "apps", Resource: "deployments", Namespaced: true, ClusterID: uid, PageNum: 1, PageSize: 50,
})
```

### 客户端选项

| 选项 | 说明 |
| --- | --- |
| `WithBaseURL` / `WithOpsBaseURL` | 主端口 / 19095 地址；经 oekit `httpjson.NormalizeBaseURL` 规范化（可省 `http://`、去尾斜杠） |
| `WithAccessKey(ak, sk)` | 机器凭据 `<AK>.<SK>`；与 `WithToken` 互斥 |
| `WithToken(jwt)` | 人类会话 JWT |
| `WithHTTPClient` / `WithTimeout` | 自定义 `*http.Client` / 单请求超时（默认 30s） |
| `WithUserAgent` | 可覆盖默认的 `kubuddy-sdk-go/<版本>`。使用 `go version -m` 检查二进制中的模块版本 |
| `WithHeader(k, v)` / `WithHeaderInjector(fn)` | 静态附加头（同名按 Add 追加；`Content-Type` 例外，按覆盖语义最后设置生效）/ 每请求动态头（traceparent、动态凭据；本 SDK 不引入 OTel 依赖） |
| `WithRetry(max, base)` / `WithRetryJitter(0~1)` | 只读请求重试次数与退避（默认 2 次 / 200ms / 20% 单边向上抖动 / 上限 5s） |
| `WithMaxResponseBytes(n)` | 响应体上限（默认 64 MiB；超限返回 `ErrResponseTooLarge`） |
| `WithRequestID(ctx, id)` | 透传 `Kb-Request-Id` 并回显到 `Response.RequestID` / `APIError.RequestID` |

### 鉴权口径

- `WithAccessKey(ak, sk)` → `Authorization: Bearer <AK>.<SK>`。服务端需显式开启
  `AUTH_ACCEPT_ACCESS_KEY=1`，且**只放行 GET/HEAD** 与 `/api/**`（登录域除外）、`/k8s-api/**`；
  RBAC 照常生效。写操作（含变更计划审批）需人类 JWT（`WithToken`）或走 MCP 审批流。
- `WithToken(jwt)` 与 `WithAccessKey` 互斥；都不设时可调匿名端点。
- `Login`、`Health`、`Ready` 和 `Metrics` 在请求头注入后移除 `Authorization`。`ListAuditEvents` 保留认证。
- REST 与 MCP 仅允许 GET、HEAD 和 OPTIONS 在同一来源内跟随跳转，请直接配置服务的最终地址。

### 错误模型

HTTP 非 2xx 或信封 `code != 200` 返回 `*kubuddy.APIError`；HTTP 200 但 `success=false`
（变更计划）返回 `*kubuddy.OperationError`。`*APIError.Unwrap` 映射哨兵错误：

```go
var apiErr *kubuddy.APIError
if errors.As(err, &apiErr) {
    log.Printf("http=%d code=%d msg=%s requestID=%s",
        apiErr.StatusCode, apiErr.Code, apiErr.Message, apiErr.RequestID)
}
switch {
case errors.Is(err, kubuddy.ErrUnauthorized):
case errors.Is(err, kubuddy.ErrForbidden):
case errors.Is(err, kubuddy.ErrNotFound):
case errors.Is(err, kubuddy.ErrBadRequest):
case errors.Is(err, kubuddy.ErrRateLimited):
case errors.Is(err, kubuddy.ErrServer):
case errors.Is(err, kubuddy.ErrOperationFailed):
case errors.Is(err, kubuddy.ErrResponseTooLarge):
}
```

按端点解析错误体：KubuddyResponse 信封、RFC 7807 ProblemDetail、变更计划 `{error,reason}` /
`{success:false,message}`、JSON-RPC `error.message`、纯文本（按 rune 截断 512 字符）。
`APIError.BizError()` 可转换为 `oekit/pkg/errors.BizError`（`BizCode`=`Code`、`HTTPCode`=`StatusCode`）。
`APIError.RawBody` 保留原始响应体（排障用，可能含敏感信息，勿直接落日志）；
`APIError.Data` 保留错误信封的 `data`（如登录 MFA 挑战 `{"mfaRequired":true}`、401 的 `data.accessState`）。

### 登录契约（`Login`）

- 成功 `data` 含 `accessToken` / `tokenId` / `mfaRecoveryCodesRemaining` 及可选
  `mfaBindRequired` / `mfaVerified`；MFA 挑战通过 HTTP 400 返回。
- 用户名或密码错误、账号锁定/过期/禁用：HTTP 401（`ErrUnauthorized`）；开启详细失败提示时
  `APIError.Data` 含 `accessState`（`locked`/`expired`/`disabled`/`passwordExpired`）。
- 参数缺失、密码非 Base64、`userSource` 非法、MFA 校验码无效：HTTP 400（`ErrBadRequest`）。
- MFA 校验码必填：HTTP 400 且信封 `data.mfaRequired=true`，返回 `*kubuddy.MFARequiredError`
  （`errors.Is(err, ErrMFARequired)` 与 `errors.Is(err, ErrBadRequest)` 均成立，
  `errors.As(err, &apiErr)` 仍可取 `*APIError`）；调用方据此提示输入 TOTP 后重试。
- 服务端内部错误（请求体非法 JSON、查询用户失败、签发令牌失败）：HTTP 500（`ErrServer`）。

### 登录后的会话操作

`Login` 会检查 `accessToken` 和 `tokenId`。缺少任一项时返回 `ErrOperationFailed`。登录结果由调用方保管，客户端不会自动将机器凭据切换为用户会话。

```go
result, err := client.Login(ctx, kubuddy.LoginRequest{
    Username: username,
    Password: password,
})
if err != nil {
    return err
}
session, err := kubuddy.NewClient(kubuddy.WithBaseURL(baseURL), kubuddy.WithToken(result.AccessToken))
if err != nil {
    return err
}
// 完成当前会话的业务操作后撤销令牌。
return session.Logout(ctx)
```

- `session.UpdatePassword(ctx, newPassword)` 修改本地账号自己的密码。
- `session.ResetUserPassword(ctx, userUID, newPassword)` 供获得对应授权的管理员按账号 UID 设置新密码。
- `session.Logout(ctx)` 只撤销当前会话。退出后清理本地令牌，丢弃对应的客户端。收到网络错误时不要假定远端已经撤销。

三个方法均要求使用 `WithToken` 创建的用户会话，传入机器身份会在本地返回 `ErrUnauthorized`。新密码由 SDK 编码后放入 JSON 请求体，长度上限为 72 字节，还必须符合服务端策略。请使用 HTTPS，避免记录请求体和令牌。上述写操作不做自动重试。

### 重试与传输（oekit 集成）

- 传输层：`oekit/pkg/httpjson.DoRaw`（ctx 感知构造请求、响应头快照、限容读体、排空复用连接）。
- 重试：只对 **GET/HEAD/OPTIONS**，默认 2 次；指数退避（200ms 起、上限 5s）+ 单边向上抖动
  （`oekit/pkg/mathx.Unstable`）+ `Retry-After` 采信（`httpjson.ParseRetryAfter`/`SelectRetryDelay`，
  支持秒数与 HTTP-date、超过 5 分钟不直接采信）；等待用 `oekit/pkg/timex.SleepContext`。
  **POST/PUT/PATCH/DELETE 永不自动重试。**
- 响应体上限默认 64 MiB，超限 fail-closed 报 `ErrResponseTooLarge`，不把半截报文交给解码层。
- base URL 规范化与文本截断分别用 `httpjson.NormalizeBaseURL` / `stringx.TruncEllipsis`。

## 变更计划（REST）

```go
plans, err := cli.ListChangePlans(ctx, kubuddy.ChangePlanQuery{
    Status: kubuddy.ChangePlanStatusPending, PageNum: 1, PageSize: 20,
})
plan, err := cli.GetChangePlan(ctx, planID)                // 详情比列表多 approvalToken
op, err := cli.ApproveChangePlan(ctx, planID, stepIDs...)  // stepIDs 为空 = 全量审批
_, err = cli.RejectChangePlan(ctx, planID, "too risky")
_, err = cli.RollbackChangePlan(ctx, planID)
_, err = cli.DeleteChangePlan(ctx, planID)
```

变更计划端点**不走 KubuddyResponse 信封**（列表 `{list,...}`、详情/审批 `{success:true,plan}`、
失败 `{success:false,message}`、未认证 401 `{error,reason}`）；SDK 已按端点正确解码。
审批 / 拒绝 / 回滚 / 删除在 REST 面需要人类 JWT（`WithToken`）；机器身份请走 MCP 变更计划工具流
（`create_plan → append_step_to_plan → finalize_plan → 用户审批 → apply_plan`）。
未认证 401 / 越权 403 为无信封 `{"error":...,"reason":...,"planId"?}` 错误。

`ChangePlanQuery` 的 `TaskID` / `ClusterID` / `Namespace` / `DangerLevel` / `Keyword` /
`ExpiresWithinMinutes` / `SortBy` / `SortOrder` 均编码到 query；`ClusterCacheQuery` 的
`LabelSelector` / `TaintSelector` / `NodeStatus` 与 `ClusterListQuery` 的 `StartTime` /
`EndTime` 同理。服务端 暂未把这些条件下传查询核（SDK 已按契约发送，修复跟踪 issue #5），
在服务端补齐前不要依赖这些过滤条件生效。

## 审计事件与探针（19095）

```go
err = cli.IterAuditEvents(ctx, kubuddy.AuditQuery{
    StartTime: "2026-12-01T00:00:00Z", EndTime: "2026-12-02T00:00:00Z", ClusterID: uid, Limit: 500,
}, func(ev kubuddy.AuditEvent) error {
    return sink.Upsert(ev.EventID, ev) // eventId 跨月唯一，幂等入库
})
h, err := cli.Health(ctx)
r, err := cli.Ready(ctx)   // 依赖不可用返回 *APIError(503)，RawBody 为 {status,checks}
m, err := cli.Metrics(ctx)
```

`StartTime` 必填（RFC3339 / RFC3339Nano / `2006-01-02`）。翻页期间 `StartTime`/`EndTime`/过滤条件
必须保持不变；`IterAuditEvents` 只更新 `Cursor`，对「游标不前进 / hasMore 但无游标」报错防死循环。

## MCP 客户端（`mcp` 包）

```go
import "github.com/tuxbuddy/kubuddy-sdk/go/mcp"

mcpCli, err := mcp.NewClient(
    mcp.WithBaseURL("http://kubuddy.kubuddy.svc:9090"),
    mcp.WithAccessKey(ak, sk),
    mcp.WithClientInfo("my-service", "1.2.3"), // 写入变更计划 client_name 与审计
    mcp.WithTimeout(2*time.Minute),            // 阻塞型工具（等待审批等）放大超时
)
tools, err := mcpCli.ListTools(ctx)
var out map[string]any
err = mcpCli.CallToolJSON(ctx, "list_clusters", map[string]any{}, &out)
```

- 首次调用自动 `initialize`（JSON 响应 + `Mcp-Session-Id` 头）与 `notifications/initialized`；其余方法
  可走 SSE 帧响应（`data:<json>`）。收到 404 `Session not found` 后，`ping` 和 `tools/list` 会重建会话并重试一次，`tools/call` 直接返回 `ErrSessionNotFound`，避免重复执行工具。
- 鉴权只认 `<AK>.<SK>`（JWT 一律 401）。`tools/list` 是逐用户裁剪子集；全量清单见
  [`../spec/mcp/tools.json`](../spec/mcp/tools.json)。
- `CallTool` 返回 `*CallToolResult`。工具级失败有两种线上形态且都会返回 `*mcp.ToolError`：
  1) `result.isError=true`；2) 服务端 `isError=false` 但正文 JSON 为 `{"success":false,...}`
  （通用工具错误、审批门拦截、能力门隐藏）。此时 `CallTool` 同时返回非 nil 结果与错误，结果仍可读取原始
  `Content`/`IsError`。`CallToolJSON` 自动把 text content 解 JSON 到 `out`，工具级失败返回
  `*mcp.ToolError` 且不覆盖 `out`。协议 / 传输 / JSON-RPC 错误（未知工具 `-32602`）为
  `*mcp.RPCError` 或 `*mcp.HTTPError`（哨兵 `ErrUnauthorized` / `ErrForbidden` / `ErrSessionNotFound` / `ErrResponseTooLarge`）。
- 传输同样经 `oekit/pkg/httpjson.DoRaw`（`WithMaxResponseBytes` 默认 64 MiB）。
- 未复用 `oekit/pkg/sse.FrameReader`：其单行上限 1 MiB，而 MCP 响应把整帧 JSON 写成单个 `data:` 行
  （大对象/日志类工具可超 1 MiB）；SDK 按整体响应体上限读取并核对 JSON-RPC 请求 ID，避免截断或串用其他请求的结果。

### 将变更交给审批人

[可编译的示例](examples/integration/plan.go)展示了如何创建计划、逐步预检和提交。业务服务要先校验目标、工具参数与权限。每次成功创建都保存 `plan.ID()`，由计划所有者在独立的人工审批流程中核准。执行程序调用 `WaitForApproval` 后还要复查工作负载 UID、资源版本和预期镜像。将这些前置条件写入 Kubernetes JSON Patch，防止检查后目标发生变化。

`ApplyAfterApproval` 每个计划句柄只发送一次。服务端关闭自动续跑时需要显式传入审批令牌。令牌不能写入日志。失去回执或收到不一致结果时，使用 `errors.Is(err, mcp.ErrPlanUnconfirmed)` 判断，按原 ID 调用 `GetPlanStatus` 核查执行结果。任务重启时不能依赖内存句柄去重。详见[服务接入指南](SERVICE_INTEGRATION.md)。

### 给可见工具显示风险和审批提示

服务端 `v0.6.6` 的 `tools/list` 返回当前账号可见的名称、说明和参数结构。需要展示风险等级、审批和预演能力时，在服务启动时加载[部署版本对应的工具清单](https://github.com/tuxbuddy/kubuddy-service/blob/v0.6.6/docs/mcp-tools.json)，并复用解析结果。以下方法从 `go/v0.10.2` 开始提供。

```go
manifest, err := mcp.ParseToolManifest(manifestJSON)
if err != nil {
    return err
}
tools, err := mcpCli.ListTools(ctx)
if err != nil {
    return err
}
for _, tool := range tools {
    hints, known := manifest.Lookup(tool)
    if !known {
        fmt.Printf("%s  风险未知\n", tool.Name)
        continue
    }
    fmt.Printf("%s  %s  只读=%t  需审批=%t\n",
        tool.Name, hints.DangerLevel, hints.ReadOnlyHint, hints.RequiresApproval)
}
```

只遍历 `ListTools` 的结果。清单匹配会检查工具名、输入结构和服务端提供的只读标记。未知工具或不匹配的声明请显示“未知”，避免把零值当作免审批。提示仅用于展示，实际权限和审批以服务端为准。

## RPC 客户端（`rpc` 包）

生产服务优先用 `NewReader`。它直接返回根包的类型，业务错误可用 `errors.Is` 分类。

```go
reader, err := rpc.NewReader(nnsClient, rpc.WithAccessKey(ak, sk))
if err != nil {
    return err
}
page, err := reader.ListK8sObjects(ctx, rpc.ObjectQuery{
    ClusterID: id, APIGroup: "apps", Resource: "deployments",
})
if err != nil {
    return err
}
for _, item := range page.List {
    handle(item.ID, item.Data)
}
```

已有 Kitex 客户端可传给 `rpc.WrapReader`，或继续调用原始 Thrift 方法读取 `PayloadJson`。`NewServiceClient` 强制使用传入的 NNS 实例，`NewClient` 仍支持本地直连。处理原始错误时可使用 `rpc.Code`、`rpc.Classify` 和 `errors.As`。查询条件和所有方法见[接入指南](SERVICE_INTEGRATION.md)。

使用受范围限制的观察凭据读取资源树时，使用 `rpc.DeploymentObserver` 的类型化方法：`ListReplicaSets`、`ListPods`、`ListEvents`、`ListServices`。它们按页返回脱敏视图并核对集群身份、UID、目标归属与分页，不经过 `Reader.ListK8sObjects` 的 `ClusterCacheItem` 校验。

需要对 ConfigMap 或目标 Deployment 做非缓存的精确核对时，使用 `GetConfigMap` 与 `GetLiveDeployment`：它们直接读取 apiserver，核对命名空间、名称、UID 与 `resourceVersion` 后返回受控视图。ConfigMap 需在服务端策略的 `configMaps` 白名单与 `configmaps` 资源授权内。

`Reader` 提供按集群 UID 查询的 `ListNamespaces`、`ListNodes`、`ListDeploymentSummaries` 与 `GetDeployment`。发布系统使用 `DeploymentObserver` 读取限定范围的工作负载树和事件。

## 任意路由

```go
resp, err := cli.Do(ctx, http.MethodGet, "/api/k8s.kubuddy.cn/v4/list-nodes", query, nil)
var out kubuddy.Page[kubuddy.Cluster]
err = cli.DoEnvelope(ctx, http.MethodGet, kubuddy.PathClusters, query, nil, &out) // 解信封 data
```

`body` 支持 `nil` / `[]byte` / `string` / `io.Reader` / 可 JSON 序列化值。只有可 JSON 序列化的值
才自动带 `Content-Type: application/json`；`[]byte` / `string` / `io.Reader` 原始 body **不**自动设置
Content-Type，需用 `WithHeader("Content-Type", ...)`（`Content-Type` 按覆盖语义：最后一次设置生效，
不与自动值重复）或 `WithHeaderInjector` 指定，例如 `/k8s-api` 的 `application/yaml`、
`application/strategic-merge-patch+json`、`application/merge-patch+json`。路径段自行 `url.PathEscape`。
`DoOps` 走 19095 端口。

## 测试与门禁

```bash
cd go
go test ./... -count=1
golangci-lint run
```

测试基于 `httptest` 假服务端，覆盖请求方法/路径/查询/鉴权/请求体/响应解析、SSE 帧、会话重建、错误形态、
只读重试与 `Retry-After` 退避、响应体上限、新端点与登录契约；并读取
[`../spec/fixtures`](../spec/fixtures/README.md) 做跨语言一致性断言（单独运行本模块包副本时自动跳过）。

## 只读核对 Deployment 与运行中的 Pod

新服务可使用 `rpc.NewDeploymentObserver` 自动读取轮换凭据，并通过 `Check` 一次完成采样与核对。参考[完整示例](examples/integration/service.go)和[服务接入指南](SERVICE_INTEGRATION.md)。以下保留 v0.3.0 的底层接法。

服务端需支持 `rollout.schema=1` 并启用观察策略。集群与工作负载范围由运维端固定。
本地 `Targets` 只校验响应，无法通过请求扩大读取范围。服务端未启用时不会降级为通用查询。

```go
cli, err := rpc.NewServiceClient(nnsClient, rpc.WithAccessKeyToken(observerToken),
    rpc.WithRPCTimeout(6*time.Second))
if err != nil { return err }
views, err := rpc.ObserveDeployments(ctx, cli, rpc.DeploymentScope{
    ClusterID: clusterID, ClusterName: clusterName, Namespace: "web",
    Targets: map[string]string{"api": "app"},
})
if err != nil { return err }
view := views["api"]
// view.Data 为已脱敏的 Deployment 投影，view.Rollout.Pods 是另一次实时采样。
```

`rpc.ErrInvalidObservation` 表示缺失、重复、范围不符或不支持的响应。业务拒绝保留 Kitex
原始错误。同步时间和 Pod 采样时间以 Unix 秒表示。使用前核对时效、Deployment UID、
资源版本、代次和副本数。逐个比对 Pod 的 spec 镜像和运行时 imageID，终止中的副本仍在列表中。
示例数据见 [观察响应](rpc/testdata/deployment-observation.json)。

核对部署清单时，`rpc.ObserveDeployments` 要求范围内所有目标齐全。诊断界面需要逐行展示缺失项时，
可改用 `rpc.ObserveDeploymentSnapshot`。它将已校验的结果放在 `Items`，将未返回的目标按名称
排序放在 `Missing`。缺失项必须标为未知。分页截断、目标越界、重复 UID、混合时刻或响应损坏
都会拒绝整次采样。两种调用均只读一页，不传递自定义筛选条件。

使用 `go list -m github.com/tuxbuddy/kubuddy-sdk/go` 核对当前模块版本。
