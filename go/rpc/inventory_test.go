package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/cloudwego/kitex/pkg/kerrors"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
)

func inventoryPage(q *ListK8sObjectsReq, items ...*K8sCacheItem) *ListK8sObjectsResp {
	return &ListK8sObjectsResp{List: items, Total: int64(len(items)), PageNum: q.GetPageNum(), PageSize: q.GetPageSize()}
}

func inventoryRow(kind, name, suffix string) *K8sCacheItem {
	payload := fmt.Sprintf(`{"id":%q,"clusterId":"cl","clusterName":"display","data":{"apiVersion":"v1","kind":%q,"metadata":{"uid":%q,"name":%q,"labels":{"zone":"demo"},"annotations":{"extra":"private"}}%s}}`, name, kind, name+"-uid", name, suffix)
	return &K8sCacheItem{Id: name, ClusterId: "cl", ClusterName: "display", PayloadJson: payload}
}

func TestInventoryReadProjection(t *testing.T) {
	cli := &scriptedClient{objects: func(q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		if q.GetClusterId() != "cl" || q.GetApiGroup() != "" || q.GetOrderBy() != "name" || q.GetPageSize() != 100 {
			t.Fatal("not cluster-scoped")
		}
		switch q.GetResource() {
		case "nodes":
			return inventoryPage(q, inventoryRow("Node", "worker-01", `,"status":{"conditions":[{"type":"Ready","status":"True"}],"allocatable":{"cpu":"1250m","memory":"4Gi"},"nodeInfo":{"osImage":"Linux","kernelVersion":"main","kubeletVersion":"v1.33.1"}}`), inventoryRow("Node", "worker-02", "")), nil
		case "namespaces":
			return inventoryPage(q, inventoryRow("Namespace", "team", `,"status":{"phase":"Active"}`), inventoryRow("Namespace", "default", "")), nil
		default:
			t.Fatal("unexpected resource", q.GetResource())
			return nil, nil
		}
	}}
	reader, _ := WrapReader(cli)
	var metrics []ReadStats
	reader = reader.WithReadHook(func(stats ReadStats) { metrics = append(metrics, stats) })
	nodes, err := reader.ListNodes(t.Context(), "cl")
	if err != nil || len(nodes) != 2 || nodes[0].Status != "Ready" || nodes[0].Labels["zone"] != "demo" || nodes[0].KubeletVersion != "v1.33.1" ||
		nodes[0].OSImage != "Linux" || nodes[0].AllocatableCPU != "1250m" || nodes[1].Status != "Unknown" {
		t.Fatalf("%+v %v", nodes, err)
	}
	raw, _ := json.Marshal(nodes)
	if strings.Contains(string(raw), "private") {
		t.Fatal("leaked annotations")
	}
	namespaces, err := reader.ListNamespaces(t.Context(), "cl")
	if err != nil || len(namespaces) != 2 || namespaces[0].Name != "default" || namespaces[1].Phase != "Active" {
		t.Fatal(namespaces, err)
	}
	for _, id := range []string{"", "*", " cl"} {
		if _, err := reader.ListNamespaces(t.Context(), id); !errors.Is(err, kubuddy.ErrBadRequest) {
			t.Fatal(err)
		}
	}
	if len(metrics) != 5 || metrics[0].Operation != "ListNodes" || metrics[1].Outcome != "ok" || metrics[2].Outcome != "bad_request" {
		t.Fatal(metrics)
	}
}

func TestInventoryDriftAndReadOutcomes(t *testing.T) {
	for _, row := range []*K8sCacheItem{
		inventoryRow("Namespace", "a", ""), inventoryRow("Node", "a", `,"status":{"conditions":[{"type":"Ready","status":"False"},{"type":"Ready","status":"True"}]}`),
		inventoryRow("Node", "bad name", ""),
	} {
		reader, _ := WrapReader(&scriptedClient{objects: func(q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
			return inventoryPage(q, row), nil
		}})
		if result, err := reader.ListNodes(t.Context(), "cl"); result != nil || !errors.Is(err, ErrInvalidResponse) {
			t.Fatal("invalid node accepted", result)
		}
	}
	if ReadOutcome(kerrors.ErrRPCTimeout) != "timeout" || !errors.Is(Classify(kerrors.ErrRPCTimeout), context.DeadlineExceeded) || !errors.Is(Classify(kerrors.ErrRPCTimeout), kerrors.ErrRPCTimeout) {
		t.Fatal("timeout classification lost")
	}
}

func TestExactDeploymentAndMultiContainerList(t *testing.T) {
	a := deploymentRow("first", "cl", "team", "api-old", "app", "reg/old:1")
	b := deploymentRow("second", "cl", "team", "api", "web", "reg/web:1")
	b.PayloadJson = strings.Replace(b.PayloadJson, `"containers":[`, `"containers":[{"name":"agent","image":"side:1","env":[{"value":"private"}]},`, 1)
	items := []*K8sCacheItem{a, b}
	calls := 0
	r, _ := WrapReader(&scriptedClient{objects: func(q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		calls++
		if q.GetClusterId() != "cl" || q.GetPageSize() != 1 || q.GetName() != "api" {
			t.Fatal(q)
		}
		i := int(q.GetPageNum()) - 1
		page := inventoryPage(q, items[i])
		page.Total = int64(len(items))
		return page, nil
	}})
	q := DeploymentQuery{ClusterID: "cl", Name: "api", Container: "web", Namespace: "team", PageSize: 1}
	state, err := r.GetDeployment(t.Context(), q)
	if err != nil || state.Name != "api" || state.Image != "reg/web:1" || calls != 2 {
		t.Fatal(state, err)
	}
	summaries, err := r.ListDeploymentSummaries(t.Context(), q)
	if err != nil || len(summaries) != 2 || len(summaries[1].Containers) != 2 || summaries[1].Containers[0].Name != "agent" {
		t.Fatal(summaries, err)
	}
	data, _ := json.Marshal(summaries)
	if strings.Contains(string(data), "private") {
		t.Fatal("leaked a container environment")
	}
	q.Namespace = "missing"
	if _, err := r.GetDeployment(t.Context(), q); !errors.Is(err, kubuddy.ErrNotFound) {
		t.Fatal(err)
	}
	q.Namespace = "team"
	q.Container = "missing"
	if _, err := r.GetDeployment(t.Context(), q); !errors.Is(err, ErrInvalidObservation) {
		t.Fatal(err)
	}
	q.Container = "web"
	q.PageNum = 2
	if _, err := r.GetDeployment(t.Context(), q); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatal(err)
	}
	q.PageNum = 1
	items = append(items, deploymentRow("third", "cl", "team", "api", "web", "reg/web:2"))
	if _, err := r.GetDeployment(t.Context(), q); !errors.Is(err, ErrInvalidResponse) {
		t.Fatal("duplicate accepted", err)
	}
}
