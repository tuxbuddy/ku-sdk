package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	nns "github.com/oekit/nns/client"
	"github.com/tuxbuddy/kubuddy-sdk/go/rpc"
)

// One observed chain for the isolated phase-B fixture. Deliberately exclude
// raw objects, endpoints and credentials. Runtime container and host identifiers
// cannot be derived from this RPC and must be checked separately on the node.
type chain struct {
	Registration  string               `json:"registration"`
	Namespace     string               `json:"namespace"`
	RootUID       string               `json:"root_uid"`
	ReplicaSetUID string               `json:"replica_set_uid"`
	Pod           string               `json:"pod"`
	PodUID        string               `json:"pod_uid"`
	Node          string               `json:"node"`
	SyncedAt      int64                `json:"synced_at"`
	ObservedAt    int64                `json:"observed_at"`
	CheckedAt     int64                `json:"checked_at"`
	Health        rpc.DeploymentStatus `json:"health"`
	Reason        string               `json:"reason"`
}

func snapshot(ctx context.Context, service *nns.ServiceClient, id, cluster string) error {
	file := os.Getenv("PAIR_OBSERVER_FILE")
	if file == "" {
		return errors.New("missing observer file")
	}
	scope := rpc.DeploymentScope{ClusterID: id, ClusterName: cluster, Namespace: "phase-b", Targets: map[string]string{"panel-api": "app"}}
	reader, err := rpc.NewDeploymentObserver(service, rpc.ObserverConfig{CredentialFile: file, RPCTimeout: 20 * time.Second, Scope: scope})
	if err != nil {
		return failure("observer", err)
	}
	tree, err := reader.GetWorkloadTree(ctx, "panel-api")
	if errors.Is(err, rpc.ErrInvalidCredential) {
		return errors.New("snapshot rejected: credential")
	}
	if err != nil {
		return failure("tree", err)
	}
	data, reason := oneChain(tree, scope)
	if reason != "" {
		return errors.New("snapshot rejected: " + reason)
	}
	return json.NewEncoder(os.Stdout).Encode(data)
}

// The SDK checks the full graph. The experiment additionally requires a
// single live replica and a bounded observation. Keep health as a separate
// result: a tree is never an approval to deploy or access host data.
func oneChain(t *rpc.WorkloadTree, scope rpc.DeploymentScope) (chain, string) {
	if t == nil || len(t.Pods) == 0 {
		return chain{}, "missing-pod"
	}
	if len(t.Pods) != 1 {
		return chain{}, "ambiguous"
	}
	d, h, p := t.Deployment, t.Health, t.Pods[0]
	if h.ClusterID == "" || h.ClusterID != scope.ClusterID || h.ClusterName != scope.ClusterName ||
		h.Namespace != scope.Namespace || d.Namespace != scope.Namespace || d.Name != "panel-api" {
		return chain{}, "scope"
	}
	if d.UID == "" || d.Deleting || h.UID != d.UID || t.Cached.UID != d.UID {
		return chain{}, "root"
	}
	if h.SyncedAt <= 0 || h.ObservedAt <= 0 || h.CheckedAt <= 0 || h.State == rpc.Stale ||
		h.CheckedAt-h.SyncedAt > 90 || h.CheckedAt-h.ObservedAt > 15 ||
		h.SyncedAt > h.CheckedAt+3 || h.ObservedAt > h.CheckedAt+3 {
		return chain{}, "window"
	}
	if p.ClusterID != h.ClusterID || p.ClusterName != h.ClusterName || p.DeploymentUID != d.UID ||
		p.UID == "" || p.Name == "" || p.ReplicaSetUID == "" || p.ReplicaSetName == "" {
		return chain{}, "pod-identity"
	}
	if p.NodeName == "" {
		return chain{}, "no-node"
	}
	if p.Deleting || !p.Ready {
		return chain{}, "not-ready"
	}
	matches := 0
	for _, r := range t.ReplicaSets {
		if r.UID == p.ReplicaSetUID && r.Name == p.ReplicaSetName && r.DeploymentUID == d.UID &&
			r.ClusterID == h.ClusterID && r.ClusterName == h.ClusterName && !r.Deleting {
			matches++
		}
	}
	if matches != 1 {
		return chain{}, "owner"
	}
	return chain{Registration: h.ClusterID, Namespace: d.Namespace, RootUID: d.UID, ReplicaSetUID: p.ReplicaSetUID,
		Pod: p.Name, PodUID: p.UID, Node: p.NodeName, SyncedAt: h.SyncedAt, ObservedAt: h.ObservedAt, CheckedAt: h.CheckedAt, Health: h.State, Reason: h.Reason}, ""
}
