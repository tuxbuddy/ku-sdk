# 用正式版 Go SDK 验证读取和观察权限

[验收范围](https://github.com/tuxbuddy/ku-sdk/issues/21) · [服务端空库演练](https://github.com/tuxbuddy/ku-service/issues/149) · [Go 接入说明](../../SERVICE_INTEGRATION.md)

`current` 使用 `github.com/tuxbuddy/ku-sdk/go@v0.10.1`，配套 [ku-service v0.6.2](https://github.com/tuxbuddy/ku-service/releases/tag/v0.6.2)。构建脚本关闭工作区，校验模块和依赖，检查二进制实际链接的 SDK 版本。无需安装其他版本。

## 复跑

1. 仅在隔离测试集群准备命名空间 `phase-a` 和唯一的 Deployment `panel-api`。单副本、单 ReplicaSet，包含 `app` 和 `helper` 两个容器。先等对象稳定、服务端缓存健康、初次同步成功。超时、同步未完成、空结果都不得作为通过。压力下实测出现过空列表和 50001，恢复同步后重新执行。
2. 从集群直读对象，逐一核对控制器 ownerReferences 中的 UID。另从该代服务端的登记记录取得集群 ID 和名称。RPC 只连本机端口，使用独立的测试网络或端口映射。
3. 分别准备受控的读取凭据文件和观察凭据文件，放在仓库外，权限 0600。前者只包含本实例专用 AK.SK，后者按[观察授权](../../SERVICE_INTEGRATION.md)签发 client.json。观察范围只含该集群、上述命名空间和 `panel-api → app`，资源为 deployments、replicasets、pods、events、services。两个角色分进程运行。下面的变量值由操作者在私有环境设置，命令不会打印文件内容。

```sh
# 从本目录执行，输出目录须尚不存在
bash build.sh ./bin-pair
kubectl --kubeconfig "$LAB_KUBECONFIG" --context "$LAB_CONTEXT" -n phase-a \
  get deployments,replicasets,pods -o jsonpath='{range .items[*]}{.kind}{" "}{.metadata.uid}{" "}{.metadata.ownerReferences[?(@.controller==true)].uid}{"\\n"}{end}'
# 按上一步的 Deployment、ReplicaSet、Pod 逐项设置独立真值
export PAIR_ROOT_UID PAIR_SET_UID PAIR_POD_UID
export PAIR_RPC_PORT PAIR_CLUSTER_ID PAIR_CLUSTER_NAME
consumer=./bin-pair/current
PAIR_READER_FILE="$LAB_READER_PATH" "$consumer" reader
PAIR_OBSERVER_FILE="$LAB_OBSERVER_PATH" "$consumer" observer
```

更换实例时同时更新地址、集群标识和两份凭据。摘要只验工作负载和容器清单，Pod UID 取自获准读取的明细。

## 切换和撤销

- 在新实例独立登记并签发两类凭据。切换读取流量前核对根 UID、目标容器以及 Deployment、ReplicaSet、Pod 的归属链。
- 轮换观察策略和 `client.json` 后撤销旧条目，重启消费进程。用新凭据验证目标可读，再确认旧凭据、错用的凭据以及授权范围外的请求均被拒绝。观察失败时禁止使用权限更大的读取凭据自动重试。
- 如需回切，使用保留的已验证实例、该实例的登记和配套凭据，重新核对 UID。回切读取流量不会撤销集群操作，变更计划需单独对账。演练结束后撤销演练凭据并清理测试环境。

## 历史验收记录

[2026-12-27 的三代客户端配对和回切记录](https://github.com/tuxbuddy/ku-sdk/blob/38ea22c5a4da1368b339755ac513b533aa72c2f4/go/examples/release-pair/README.md)保留了当时的源码、依赖版本、观测结果与限制。历史版本已退出当前构建，记录中的旧版下载地址可能失效。

## B08 · 同名对象的独立观察

[SDK #21](https://github.com/tuxbuddy/ku-sdk/issues/21) · [双集群演练 #34](https://github.com/tuxbuddy/deploy/issues/34) · [受限观察边界](https://github.com/tuxbuddy/ku-service/blob/c07df6f7d99f0241bb6d41e3421ef0870e64c6a5/docs/observer-identity.md)

`snapshot` 模式只在回环端口读取 `phase-b/panel-api` 的 `app` 容器，所需资源为 deployments、replicasets、pods 和 services。每个集群各用独立观察文件。分别运行下列命令，文件和输出仅保存在隔离目录。此模式不读取预期 UID。比较前，另从集群直读根对象、控制者和 Pod，再到对应节点核对运行时容器。

```sh
umask 077
bash build.sh ./bin-observe
PAIR_RPC_PORT="$RPC_PORT" PAIR_CLUSTER_ID="$CLUSTER_ID" \
  PAIR_CLUSTER_NAME="$CLUSTER_NAME" PAIR_OBSERVER_FILE="$CLIENT_FILE" \
  ./bin-observe/current snapshot > "$LAB_DIR/current.json"
```

[样例](current/snapshot.go) 在 SDK 对象图校验后只接受一条就绪的 Pod 链。根代次变化、父 UID 缺失、Pod 不唯一、缺节点名、删除中、缓存超过 90 秒、观察超过 15 秒或时钟超前超过 3 秒时停止。无权时返回非零退出码，禁止读取旧文件作回退。每次输出保留 `health` 和 `reason`，不能用读到身份来判定版本健康、镜像可信或允许发布。

本地登记号只在本服务实例内有效。测试台另行记录来源实例、集群锚点、节点 UID、模拟宿主映射、运行时容器 ID、采样时刻与绑定有效期。任一缺失，或当前无权查看时，不得仅凭名称关联。此示例没有跨产品 API、凭据兑换或宿主访问能力。
