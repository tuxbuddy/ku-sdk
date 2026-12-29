package main

import (
	"testing"

	"github.com/tuxbuddy/kubuddy-sdk/go/rpc"
)

func TestOneChain(t *testing.T) {
	scope := rpc.DeploymentScope{ClusterID: "reg", ClusterName: "lab", Namespace: "phase-b", Targets: map[string]string{"panel-api": "app"}}
	sample := func() *rpc.WorkloadTree {
		d := rpc.DeploymentState{Name: "panel-api", Namespace: "phase-b", UID: "d1"}
		return &rpc.WorkloadTree{Deployment: d, Cached: d,
			Health:      rpc.WorkloadHealth{Namespace: "phase-b", ClusterID: "reg", ClusterName: "lab", UID: "d1", SyncedAt: 10, ObservedAt: 90, CheckedAt: 100, WorkloadCheck: rpc.WorkloadCheck{State: rpc.Matched}},
			ReplicaSets: []rpc.ReplicaSetObservation{{UID: "r1", Name: "replica", DeploymentUID: "d1", ClusterID: "reg", ClusterName: "lab"}},
			Pods:        []rpc.PodObservation{{UID: "p1", Name: "same", Ready: true, NodeName: "node", ReplicaSetUID: "r1", ReplicaSetName: "replica", DeploymentUID: "d1", ClusterID: "reg", ClusterName: "lab"}},
		}
	}
	if got, reason := oneChain(sample(), scope); reason != "" || got.PodUID != "p1" || got.RootUID != "d1" || got.Registration != "reg" {
		t.Fatal(got)
	}
	for name, mutate := range map[string]func(*rpc.WorkloadTree){
		"different registration": func(v *rpc.WorkloadTree) { v.Health.ClusterID = "other" },
		"namespace":              func(v *rpc.WorkloadTree) { v.Deployment.Namespace = "other" },
		"changed root":           func(v *rpc.WorkloadTree) { v.Cached.UID = "old" },
		"owner":                  func(v *rpc.WorkloadTree) { v.ReplicaSets[0].DeploymentUID = "old" },
		"foreign owner":          func(v *rpc.WorkloadTree) { v.ReplicaSets[0].ClusterName = "other" },
		"not ready":              func(v *rpc.WorkloadTree) { v.Pods[0].Ready = false },
		"pod missing":            func(v *rpc.WorkloadTree) { v.Pods = nil },
		"ambiguous":              func(v *rpc.WorkloadTree) { v.Pods = append(v.Pods, v.Pods[0]) },
		"missing UID":            func(v *rpc.WorkloadTree) { v.Pods[0].UID = "" },
		"unassigned":             func(v *rpc.WorkloadTree) { v.Pods[0].NodeName = "" },
		"terminating":            func(v *rpc.WorkloadTree) { v.Pods[0].Deleting = true },
		"old cache":              func(v *rpc.WorkloadTree) { v.Health.SyncedAt-- },
		"late":                   func(v *rpc.WorkloadTree) { v.Health.ObservedAt = 84 },
		"future":                 func(v *rpc.WorkloadTree) { v.Health.ObservedAt = 104 },
		"stale":                  func(v *rpc.WorkloadTree) { v.Health.State = rpc.Stale },
	} {
		t.Run(name, func(t *testing.T) {
			v := sample()
			mutate(v)
			if got, reason := oneChain(v, scope); reason == "" || got != (chain{}) {
				t.Fatalf("unexpected chain: %+v", got)
			}
		})
	}
}
