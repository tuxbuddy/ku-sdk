package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
)

func treeSample(t *testing.T, change func(*treeEnvelope)) *ListK8sObjectsResp {
	t.Helper()
	page := examplePage()
	item := page.List[0]
	page.PageSize = 1
	var doc treeEnvelope
	if err := json.Unmarshal([]byte(item.PayloadJson), &doc.Root); err != nil {
		t.Fatal(err)
	}
	doc.Schema = 1
	doc.Live = doc.Root.Data
	doc.ReplicaSets = []ReplicaSetObservation{{Kind: "ReplicaSet", Name: "api-123", UID: "s1", DeploymentName: "api", DeploymentUID: "sample-uid", ClusterID: item.ClusterId, ClusterName: item.ClusterName, Replicas: 1, ReadyReplicas: 1, AvailableReplicas: 1}}
	runtime := doc.Root.Rollout.Pods[0]
	doc.Pods = []PodObservation{{Kind: "Pod", UID: "p1", Name: runtime.Name, Ready: true, Restarts: 2, Image: runtime.Image, DeploymentName: "api", DeploymentUID: "sample-uid", ReplicaSetName: "api-123", ReplicaSetUID: "s1", ClusterID: item.ClusterId, ClusterName: item.ClusterName}}
	doc.Services = []ServiceObservation{{Kind: "Service", Name: "web", UID: "s2", DeploymentNames: []string{"api"}, Ports: []ServicePortObservation{{Port: 80, Protocol: "TCP"}}, ClusterID: item.ClusterId, ClusterName: item.ClusterName}}
	if change != nil {
		change(&doc)
	}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	item.PayloadJson = string(raw)
	return page
}
func testTreeObserver(t *testing.T, f readerFunc) *DeploymentObserver {
	t.Helper()
	file := filepath.Join(t.TempDir(), "credential")
	replaceFile(t, file, testCredential("a"))
	return &DeploymentObserver{reader: f, file: file, scope: exampleScope(), slots: make(chan struct{}, 2)}
}
func TestTreeHealthAndOwnership(t *testing.T) {
	now := time.Unix(fixtureTime, 0)
	parse := func(page *ListK8sObjectsResp) (*WorkloadTree, error) {
		return decodeTree(page, exampleScope(), "api", now, AssessmentPolicy{})
	}
	tree, err := parse(treeSample(t, nil))
	if err != nil || tree.Health.State != Matched || tree.Health.CacheAgeSeconds != 7 || tree.Health.SampleAgeSeconds != 0 || tree.Health.UID != "sample-uid" || len(tree.Health.Pods) != 1 || tree.Health.Pods[0].Digest != tree.Health.Digest {
		t.Fatalf("bad report: %+v %v", tree, err)
	}
	for name, change := range map[string]func(*treeEnvelope){
		"different live UID":      func(d *treeEnvelope) { d.Live = []byte(strings.Replace(string(d.Live), "sample-uid", "old", 1)) },
		"replicaset moved":        func(d *treeEnvelope) { d.ReplicaSets[0].DeploymentUID = "new" },
		"pod reparented":          func(d *treeEnvelope) { d.Pods[0].ReplicaSetUID = "other" },
		"pod wrong name":          func(d *treeEnvelope) { d.Pods[0].ReplicaSetName = "other" },
		"contradictory readiness": func(d *treeEnvelope) { d.Pods[0].Ready = false },
		"mixed credentials":       func(d *treeEnvelope) { d.Pods[0].ClusterName = "prod" },
		"foreign service":         func(d *treeEnvelope) { d.Services[0].DeploymentNames = append(d.Services[0].DeploymentNames, "other") },
		"missing list":            func(d *treeEnvelope) { d.Services = nil },
		"duplicate UID":           func(d *treeEnvelope) { d.Services[0].UID = "p1" },
		"truncated runtime":       func(d *treeEnvelope) { d.Root.Rollout.Pods = nil },
		"unsupported schema":      func(d *treeEnvelope) { d.Schema++ },
		"negative count":          func(d *treeEnvelope) { d.ReplicaSets[0].ReadyReplicas = -1 },
		"invalid port":            func(d *treeEnvelope) { d.Services[0].Ports[0].Port = 0 },
		"runtime mismatch":        func(d *treeEnvelope) { d.Pods[0].Image = "foreign" },
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := parse(treeSample(t, change)); err == nil || got != nil {
				t.Fatal("accepted invalid tree")
			}
		})
	}
	for _, change := range []func(*ListK8sObjectsResp){
		func(p *ListK8sObjectsResp) { p.Total = 2 }, func(p *ListK8sObjectsResp) { p.List[0].DeleteTime = "now" },
		func(p *ListK8sObjectsResp) { p.List[0].Id = "other" }, func(p *ListK8sObjectsResp) { p.List[0].PayloadJson = strings.Repeat("x", 2<<20+1) },
	} {
		p := treeSample(t, nil)
		change(p)
		if got, err := parse(p); !errors.Is(err, ErrInvalidResponse) || got != nil {
			t.Fatal("accepted invalid page")
		}
	}
	stale, err := parse(treeSample(t, func(d *treeEnvelope) { d.Root.Rollout.SyncedAt = fixtureTime - 91 }))
	if err != nil || stale.Health.State != Stale || stale.Health.CacheAgeSeconds != 91 {
		t.Fatal("stale observation lost")
	}
	scaled, err := parse(treeSample(t, func(d *treeEnvelope) {
		d.Live = []byte(strings.Replace(string(d.Live), `"replicas":1`, `"replicas":0`, 1))
		d.Root.Data = d.Live
		d.Root.Rollout.Pods = []ObservedPod{}
		d.Pods = []PodObservation{}
		d.Services = []ServiceObservation{}
	}))
	if err != nil || scaled.Health.State == Matched || scaled.Deployment.Desired == nil || *scaled.Deployment.Desired != 0 {
		t.Fatal("scale-to-zero lost", err)
	}
}

func waitTreeReaders(t *testing.T, o *DeploymentObserver, n int) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		o.mu.Lock()
		total := 0
		for _, v := range o.inflight {
			total += v.waiters
		}
		o.mu.Unlock()
		if total == n {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("in-flight callers did not join")
}

func TestTreeCoalescingCancellationAndRotation(t *testing.T) {
	sample := treeSample(t, nil)
	started := make(chan string, 4)
	finish := make(chan struct{})
	o := testTreeObserver(t, func(ctx context.Context, q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		token, err := observerCredential(ctx)
		if err != nil || q.GetApiGroup() != "apps" || q.GetClusterId() != "cluster-1" || q.GetResource() != "workloadtrees" || q.GetName() != "api" || q.GetPageNum() != 1 || q.GetPageSize() != 1 {
			return nil, ErrInvalidCredential
		}
		started <- token
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-finish:
			return sample, nil
		}
	})
	stats := make(chan ReadStats, 6)
	o.onRead = func(e ReadStats) { stats <- e }
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	canceled := make(chan error, 1)
	go func() { _, err := o.GetWorkloadHealth(ctx, "api"); canceled <- err }()
	select {
	case v := <-started:
		if v != testToken("a") {
			t.Fatal("wrong credential")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("call did not start")
	}
	got := make(chan *WorkloadTree, 3)
	read := func() {
		tree, err := o.GetWorkloadTree(t.Context(), "api")
		if err != nil {
			t.Error(err)
		}
		got <- tree
	}
	go read()
	go read()
	waitTreeReaders(t, o, 3)
	cancel()
	if err := <-canceled; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	replaceFile(t, o.file, testCredential("b"))
	go read()
	select {
	case v := <-started:
		if v != testToken("b") {
			t.Fatal("shared across credential boundary")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("rotated caller blocked")
	}
	close(finish)
	first, second, third := <-got, <-got, <-got
	if first == nil || second == nil || third == nil || len(started) != 0 {
		t.Fatal("wrong in-flight count")
	}
	first.Pods[0].Name = "changed"
	second.Services[0].DeploymentNames[0] = "changed"
	if second.Pods[0].Name == "changed" || third.Pods[0].Name == "changed" || third.Services[0].DeploymentNames[0] == "changed" || first.Services[0].DeploymentNames[0] == "changed" {
		t.Fatal("shared mutable data")
	}
	shared := 0
	for range 4 {
		v := <-stats
		if v.Shared {
			shared++
		}
		if v.Outcome != "ok" && v.Outcome != "canceled" {
			t.Fatal(v)
		}
	}
	if shared != 2 {
		t.Fatal("incorrect read metrics", shared)
	}
	if _, err := o.GetWorkloadHealth(t.Context(), "api"); err != nil || len(started) != 1 {
		t.Fatal("unexpected result cache", err)
	}
}

func TestTreeDeadlineAndNoFallback(t *testing.T) {
	var calls atomic.Int32
	o := testTreeObserver(t, func(ctx context.Context, _ *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		calls.Add(1)
		<-ctx.Done()
		return nil, ctx.Err()
	})
	o.timeout = 10 * time.Millisecond
	if _, err := o.GetWorkloadTree(t.Context(), "api"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal(err)
	}
	if _, err := o.GetWorkloadTree(t.Context(), "other"); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatal(err)
	}
	if _, err := o.GetWorkloadHealth(t.Context(), "api", AssessmentPolicy{ClockSkew: -1}); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("unexpected retry")
	}
	o.reader = readerFunc(func(context.Context, *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		calls.Add(1)
		return nil, kubuddy.ErrForbidden
	})
	if _, err := o.GetWorkloadTree(t.Context(), "api"); !errors.Is(err, kubuddy.ErrForbidden) || calls.Load() != 2 {
		t.Fatal("forbidden call retried", err)
	}
}
