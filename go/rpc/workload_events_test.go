package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
)

func TestWorkloadEventIdentity(t *testing.T) {
	scope := exampleScope()
	sample := func(mutate func(*WorkloadEvents)) *ListK8sObjectsResp {
		doc := struct {
			Schema int `json:"schema"`
			WorkloadEvents
		}{1, WorkloadEvents{
			ClusterID: scope.ClusterID, ClusterName: scope.ClusterName, Namespace: "web", Name: "api", Container: "app",
			DeploymentUID: "d", ObservedAt: 123, SyncedAt: 121, Events: []EventObservation{{ClusterID: scope.ClusterID, ClusterName: scope.ClusterName, Kind: "Event", UID: "e", Name: "api.test", DeploymentName: "api", DeploymentUID: "d", InvolvedKind: "Deployment", InvolvedUID: "d", InvolvedName: "api"}},
		}}
		if mutate != nil {
			mutate(&doc.WorkloadEvents)
		}
		data, err := json.Marshal(doc)
		if err != nil {
			t.Fatal(err)
		}
		return &ListK8sObjectsResp{Total: 1, PageNum: 1, PageSize: 1, List: []*K8sCacheItem{{Id: "d", ClusterId: scope.ClusterID, ClusterName: scope.ClusterName, PayloadJson: string(data)}}}
	}
	for _, change := range []func(*WorkloadEvents){
		func(p *WorkloadEvents) { p.DeploymentUID = "new" },
		func(p *WorkloadEvents) { p.Container = "sidecar" },
		func(p *WorkloadEvents) { p.Events = nil },
		func(p *WorkloadEvents) { p.Events[0].InvolvedUID = "old" },
		func(p *WorkloadEvents) { p.Events[0].DeploymentUID = "old" },
		func(p *WorkloadEvents) { p.Events[0].ClusterID = "foreign" },
		func(p *WorkloadEvents) { p.Events = append(p.Events, p.Events[0]) },
	} {
		if _, err := decodeWorkloadEvents(sample(change), scope, "api"); err == nil {
			t.Fatal("accepted inconsistent event page")
		}
	}
	empty, err := decodeWorkloadEvents(sample(func(p *WorkloadEvents) { p.Events = []EventObservation{} }), scope, "api")
	if err != nil || len(empty.Events) != 0 || empty.DeploymentUID != "d" {
		t.Fatal(empty, err)
	}
	page := sample(nil)
	tree := treeSample(t, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	started := make(chan struct{})
	release := make(chan struct{})
	obs := testTreeObserver(t, func(ctx context.Context, q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		if q.GetResource() == "workloadtrees" {
			close(started)
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-release:
				return tree, nil
			}
		}
		if q.GetResource() != "workloadevents" || q.GetApiGroup() != "apps" || q.GetName() != "api" || q.GetPageNum() != 1 || q.GetPageSize() != 1 {
			return nil, ErrInvalidResponse
		}
		return page, nil
	})
	done := make(chan error, 1)
	go func() { _, err := obs.GetWorkloadTree(ctx, "api"); done <- err }()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	got, err := obs.GetWorkloadEvents(ctx, "api")
	close(release)
	if treeErr := <-done; treeErr != nil || err != nil || len(got.Events) != 1 || got.DeploymentUID != "d" {
		t.Fatal(treeErr, err)
	}
	if _, err = obs.GetWorkloadEvents(ctx, "other"); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatal(err)
	}
}
