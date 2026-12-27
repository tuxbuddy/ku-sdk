# Go 消费者配对验收

[跟踪 #21](https://github.com/tuxbuddy/ku-sdk/issues/21) · [服务端空库和回切](https://github.com/tuxbuddy/ku-service/issues/149) · 2026-12-27 UTC

这里运行三个独立的消费方。各自使用独立模块，关闭工作区，按各自的 go.sum 校验。历史依赖保留原始路径，仓库更名后仍按标签对应的模块声明下载。新项目使用 [Go 接入说明](../../SERVICE_INTEGRATION.md)。

| 二进制 | 模块标签及提交 | 已测服务端 | 实际结果 |
| --- | --- | --- | --- |
| legacy | `github.com/yi-nology/kubuddy-sdk/go@v0.9.0` · `4a536a1` | 0.5.5 | ListDeployments 命中指定容器。ReplicaSet 与 Pod 的 UID 分别命中。Pod 没有父 UID，最后一段归属未知。 |
| current | `github.com/tuxbuddy/kubuddy-sdk/go@v0.10.0` · `ce808d2` | 0.6.0 | ListDeploymentSummaries 返回两个容器，观察接口返回的树和事件根 UID 与独立记录一致。 |
| renamed | `github.com/tuxbuddy/ku-sdk/go@v0.10.1` · `ac6755b` | 0.6.0、0.6.1 | 两次独立登记，摘要与受限观察均命中同一组 UID。 |

三个模块都按发布标签实际下载、校验并链接。源码直连未测，本地 replace 未使用。build.sh 在临时目录中仅替换第三个样例的包路径、模块标识、锁定版本及对应校验和。构建失败时保留错误，不自动转用本机仓库。验收使用 Go 1.27.5，Linux arm64 服务端、PostgreSQL 16.16 与一次性 Kubernetes 1.31 集群。这里只验证一个集群和两代独立登记，双集群同名对象、容器级归属、重建和迟到数据仍由 B08 覆盖。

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

切换另一组时同步更换地址、集群标识、二进制和两个凭据文件。摘要只验工作负载和容器清单，Pod UID 必须取自批准的明细。旧服务端缺少 Pod 父 UID 时只报告已核实的两个独立 UID，不用对象名拼出归属。

## 切换、拒绝与回退

- 在新实例独立登记，重签两类凭据。保留旧实例和旧消费者。先并行核对根 UID、所选容器及批准的明细，再切换读取流量。
- 更换观察策略和 client.json，撤除旧条目并重启消费进程。实测旧观察文件在相同集群登记上返回 40101，新文件成功，读取凭据仍有效。旧实例 AK.SK 在新实例返回 40101。把两类文件互换时，两代样例四次调用全部失败。观察样例额外要求拒绝白名单外目标。
- 新版观察聚合请求带旧实例自己的观察凭据访问 0.5.5，返回 40301。禁用该能力，禁止用权限更大的读取凭据重试。
- 回切时停止新消费者，切回旧服务入口、登记和旧消费者。复测分项查询并从集群再次核对 UID。实测原 Deployment、ReplicaSet、Pod 三个 UID 均保持一致。读路径回切不撤销集群操作，变更计划需另外对账。完成后撤销演练凭据，清理临时集群和二进制目录。
