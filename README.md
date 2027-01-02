# KuBuddy SDK

[Go SDK v0.11.0](https://github.com/tuxbuddy/kubuddy-sdk/releases/tag/go/v0.11.0) 配套 [KuBuddy v0.10.0](https://github.com/tuxbuddy/kubuddy-service/releases/tag/v0.10.0)。Go 1.26 及以上可直接安装。

```sh
go get github.com/tuxbuddy/kubuddy-sdk/go@v0.11.0
go install github.com/tuxbuddy/kubuddy-sdk/go/cmd/kubuddy-observer@v0.11.0
```

旧项目可继续固定 `github.com/tuxbuddy/ku-sdk/go@v0.10.1`。升级时请统一替换导入，不要在旧路径使用 `@latest`。详见[迁移与回切](go/CHANGELOG.md)。

## 如何选择接口

| 业务场景 | 接口 | 访问控制 |
| --- | --- | --- |
| 发布中心核对镜像、工作负载和事件 | `rpc.NewDeploymentObserver` | 挂载服务自己的授权文件，限定目标与资源类型 |
| 查询集群和缓存对象 | `rpc.NewReader` | 独立机器凭据，限制可读集群 |
| 管理会话和业务资源 | [HTTP 客户端](go/README.md) | 通过 KuBuddy 登录或授权的机器凭据 |
| 创建并执行变更计划 | [MCP 客户端](go/mcp) | 独立审批，保存计划 ID 和执行结果 |

[服务接入指南](go/SERVICE_INTEGRATION.md) · [可编译示例](go/examples/integration/) · [版本说明](go/CHANGELOG.md) · [接口规范](spec/README.md) · [部署文档](https://tuxbuddy.github.io/kubuddy/guide/sdk.html)

## 开发与校验

Go 模块放在 `go/`，对应的发布标签以 `go/v` 开头。变更接口时在同级检出服务端仓库并执行以下检查。

```sh
python3 tools/sync-spec.py --service ../kubuddy-service --check
python3 tools/check-spec.py
python3 -m unittest discover -s tools -p 'test_*.py'
(cd go && go mod verify && go vet ./... && go test -race ./...)
```

[其他语言的接入约定](spec/conventions.md)覆盖请求、错误、分页、权限和观察凭据。
