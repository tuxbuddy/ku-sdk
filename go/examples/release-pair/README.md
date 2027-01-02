# 用正式版 Go SDK 验证读取和观察权限

[验收范围](https://github.com/tuxbuddy/kubuddy-sdk/issues/21) · [服务端空库演练](https://github.com/tuxbuddy/kubuddy-service/issues/149) · [Go 接入说明](../../SERVICE_INTEGRATION.md)

[`current`](current) 使用 `github.com/tuxbuddy/kubuddy-sdk/go@v0.11.0`，配套 [KuBuddy 服务端 v0.10.0](https://github.com/tuxbuddy/kubuddy-service/releases/tag/v0.10.0)。新项目可直接参考[接入说明](../../README.md)。

`build.sh` 同时生成 `current` 和 `legacy` 两个客户端。兼容性测试在临时目录用同一份源码构建 `github.com/tuxbuddy/ku-sdk/go@v0.10.1`，旧版校验值保存在 [legacy.gosum](legacy.gosum)。脚本禁用工作区，分别检查依赖、运行测试并核对二进制实际链接的版本，遇到模块替换或混用两个模块时失败。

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

复测旧模块时，将上面的 `consumer` 设为 `./bin-pair/legacy`，重新运行两条读取命令。更换实例时同时更新地址、集群标识和两份凭据。摘要只验工作负载和容器清单，Pod UID 取自获准读取的明细。

## 切换和撤销

- 在新实例独立登记并签发两类凭据。切换读取流量前核对根 UID、目标容器以及 Deployment、ReplicaSet、Pod 的归属链。
- 轮换观察策略和 `client.json` 后撤销旧条目，重启消费进程。用新凭据验证目标可读，再确认旧凭据、错用的凭据以及授权范围外的请求均被拒绝。观察失败时禁止使用权限更大的读取凭据自动重试。
- 如需回切，使用保留的已验证实例、该实例的登记和配套凭据，重新核对 UID。回切读取流量不会撤销集群操作，变更计划需单独对账。演练结束后撤销演练凭据并清理测试环境。

## 历史验收记录

[2026-12-27 的三代客户端配对和回切记录](https://github.com/tuxbuddy/kubuddy-sdk/blob/38ea22c5a4da1368b339755ac513b533aa72c2f4/go/examples/release-pair/README.md)保留了当时的源码、依赖版本、观测结果与限制。历史版本已退出当前构建，记录中的旧版下载地址可能失效。

## B08 · 同名对象的独立观察

[SDK #21](https://github.com/tuxbuddy/kubuddy-sdk/issues/21) · [双集群演练 #34](https://github.com/tuxbuddy/deploy/issues/34) · [受限观察边界](https://github.com/tuxbuddy/kubuddy-service/blob/c07df6f7d99f0241bb6d41e3421ef0870e64c6a5/docs/observer-identity.md)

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

### 2026-12-28 双集群结果

[逐例真值和回放命令](https://github.com/tuxbuddy/deploy/blob/41e7f468d8e8cbdc6f24dc4b9830d9755ec82146/scripts/ci/b08/README.md) · [隔离实跑](https://github.com/tuxbuddy/deploy/actions/runs/52257607039/job/161603410244) · [原始脱敏记录](https://github.com/tuxbuddy/deploy/blob/41e7f468d8e8cbdc6f24dc4b9830d9755ec82146/scripts/ci/b08/sample.json)

实际运行的消费者提交为 `01ba2062ff79e4663dc13fc67b7bd8839deaa8d0`。同一临时来源分别登记两套独立 kind 集群。使用相同的命名空间、Deployment、ReplicaSet、Pod 和容器名。以 Kubernetes 直接读取的控制关系为真值，另从各自节点核对容器和采样区间。

| 组别 | 应命中 | 命中 | 漏采 | 错绑 | 明确拒绝 | 越权输出 |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| B 对照两次、A 单次脉冲 | 3 | 3 | 0 | 0 | 0 | 0 |
| A 原节点重建、跨节点重调度 | 2 | 2 | 0 | 0 | 0 | 0 |
| B 短生命周期、重建同名根 | 2 | 2 | 0 | 0 | 0 | 0 |
| B 凭据读 A、撤销 A 授权 | 0 | 0 | 0 | 0 | 2 | 0 |
| B 保留授权、A 重新启用 | 2 | 2 | 0 | 0 | 0 | 0 |

初始同步和重建期间出现过 `50001`，只在同步就绪后计分。客户端跨登记读取因凭据不匹配被拒，服务端撤权返回 `40101`。拒绝时未输出身份链。所有正例均保留实验标签的 `drift / unpinned_image` 健康结论。短生命周期样本延后 17.57 秒送入隔离对账器，只匹配旧的 Pod 和容器身份。模拟宿主映射、迟到样本回放均不能代替现场历史授权验证。未做十集群、浏览器或跨产品权限兑换。
