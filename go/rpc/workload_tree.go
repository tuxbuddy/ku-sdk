package rpc

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
	"github.com/yi-nology/kubuddy-sdk/go/internal/observerconfig"
)

// WorkloadHealth is diagnostic, never a deployment or rollback authorization.
// CheckedAt, SyncedAt and ObservedAt are UTC Unix seconds. CacheAgeSeconds and
// SampleAgeSeconds are measured on the caller's clock and clamped at zero.
type WorkloadHealth struct {
	WorkloadCheck
	ClusterID        string `json:"clusterId"`
	ClusterName      string `json:"clusterName"`
	Namespace        string `json:"namespace"`
	UID              string `json:"uid"`
	CheckedAt        int64  `json:"checkedAt"`
	SyncedAt         int64  `json:"syncedAt"`
	ObservedAt       int64  `json:"observedAt"`
	CacheAgeSeconds  int64  `json:"cacheAgeSeconds"`
	SampleAgeSeconds int64  `json:"sampleAgeSeconds"`
}

// WorkloadTree represents one exact target. Deployment is the live root,
// Cached is the independent server cache. History uses ReplicaSets. Events
// require a separate grant and are never fetched by the tree RPC.
type WorkloadTree struct {
	Deployment  DeploymentState         `json:"deployment"`
	Cached      DeploymentState         `json:"cached"`
	Health      WorkloadHealth          `json:"health"`
	ReplicaSets []ReplicaSetObservation `json:"replicaSets"`
	Pods        []PodObservation        `json:"pods"`
	Services    []ServiceObservation    `json:"services"`
}

type treeEnvelope struct {
	Schema      int                     `json:"schema"`
	Root        DeploymentObservation   `json:"root"`
	Live        json.RawMessage         `json:"live"`
	ReplicaSets []ReplicaSetObservation `json:"replicaSets"`
	Pods        []PodObservation        `json:"pods"`
	Services    []ServiceObservation    `json:"services"`
}

// GetWorkloadTree reads an aggregate tree in one RPC. Concurrent calls to
// the same observer, credential and target can share the wire response.
// All returned data is caller-owned. There is no result cache or fallback.
// Use Health.State before displaying a current value. In particular Stale
// preserves the diagnostic times without asserting current health.
func (o *DeploymentObserver) GetWorkloadTree(ctx context.Context, name string, policy ...AssessmentPolicy) (*WorkloadTree, error) {
	return o.workload(ctx, name, "GetWorkloadTree", policy)
}

// GetWorkloadHealth uses the same sample and checks as GetWorkloadTree.
// The optional policy has the same defaults as AssessDeployments.
func (o *DeploymentObserver) GetWorkloadHealth(ctx context.Context, name string, policy ...AssessmentPolicy) (*WorkloadHealth, error) {
	tree, err := o.workload(ctx, name, "GetWorkloadHealth", policy)
	if err != nil {
		return nil, err
	}
	return &tree.Health, nil
}

func (o *DeploymentObserver) workload(ctx context.Context, name, op string, policies []AssessmentPolicy) (tree *WorkloadTree, err error) {
	if o == nil || o.reader == nil {
		return nil, kubuddy.ErrBadRequest
	}
	start := time.Now()
	shared := false
	defer func() { o.onRead.finish(op, start, shared, err) }()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if !o.scope.target(name) || len(policies) > 1 {
		return nil, kubuddy.ErrBadRequest
	}
	var policy AssessmentPolicy
	if len(policies) == 1 {
		policy = policies[0]
	}
	if !policy.defaults() {
		return nil, kubuddy.ErrBadRequest
	}
	scope, token, err := readObserverCredential(o.file, o.scope)
	if err != nil {
		return nil, err
	}
	if o.allowCluster != nil && !o.allowCluster(scope.ClusterID, scope.ClusterName) {
		return nil, ErrInvalidCredential
	}
	page, shared, err := o.readAggregate(ctx, scope, token, name, "workloadtrees")
	if err != nil {
		return nil, err
	}
	tree, err = decodeTree(page, scope, name, time.Now(), policy)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return tree, err
}

func decodeTree(page *ListK8sObjectsResp, scope DeploymentScope, name string, now time.Time, policy AssessmentPolicy) (*WorkloadTree, error) {
	if page == nil || page.PageNum != 1 || page.PageSize != 1 || page.Total != 1 || len(page.List) != 1 {
		return nil, ErrInvalidResponse
	}
	item := page.List[0]
	var doc treeEnvelope
	if item == nil || item.DeleteTime != "" || item.Id == "" || item.ClusterId != scope.ClusterID || item.ClusterName != scope.ClusterName ||
		len(item.PayloadJson) > 2<<20 || json.Unmarshal([]byte(item.PayloadJson), &doc) != nil || doc.Schema != 1 ||
		doc.Root.DeleteTime != nil || doc.Root.ID != item.Id || doc.Root.HealthValue != item.HealthValue || doc.Root.ClusterID != item.ClusterId || doc.Root.ClusterName != item.ClusterName ||
		doc.ReplicaSets == nil || doc.Pods == nil || doc.Services == nil || len(doc.ReplicaSets) > int(MaxObserverResourceItems) ||
		len(doc.Services) > int(MaxObserverResourceItems) || len(doc.Pods) != len(doc.Root.Rollout.Pods) || len(doc.Pods) > 100 {
		return nil, ErrInvalidResponse
	}
	container := scope.Targets[name]
	root, err := DecodeDeployment(doc.Live, container)
	if err != nil || !treeState(root, scope, name) {
		return nil, ErrInvalidObservation
	}
	cached, err := DecodeDeployment(doc.Root.Data, container)
	if err != nil || !treeState(cached, scope, name) || cached.UID != root.UID {
		return nil, ErrInvalidObservation
	}
	if !doc.validGraph(scope, root) {
		return nil, ErrInvalidObservation
	}
	// Reuse the complete observer checks, including timestamp order, digest
	// policy and cache consistency. Only the requested target is expected.
	single := scope
	single.Targets = map[string]string{name: container}
	report, err := AssessDeployments(single, &DeploymentSnapshot{Items: map[string]DeploymentObservation{name: doc.Root}}, []DeploymentState{root}, now, policy)
	if err != nil {
		return nil, err
	}
	health := WorkloadHealth{
		WorkloadCheck: report.Workloads[0], UID: root.UID, ClusterID: report.ClusterID, ClusterName: report.ClusterName, Namespace: report.Namespace,
		CheckedAt: report.CheckedAt, SyncedAt: report.SyncedAt, ObservedAt: report.ObservedAt,
		CacheAgeSeconds: max(0, report.CheckedAt-report.SyncedAt), SampleAgeSeconds: max(0, report.CheckedAt-report.ObservedAt),
	}
	return &WorkloadTree{Deployment: root, Cached: cached, Health: health, ReplicaSets: doc.ReplicaSets, Pods: doc.Pods, Services: doc.Services}, nil
}

func treeState(d DeploymentState, scope DeploymentScope, name string) bool {
	return d.Name == name && d.Namespace == scope.Namespace && d.UID != "" && d.ResourceVersion != "" && d.Generation > 0 &&
		!d.Deleting && d.Image != "" && d.Desired != nil && *d.Desired >= 0 && d.Replicas >= 0 && d.Updated >= 0 && d.Ready >= 0 && d.Available >= 0 && d.Unavailable >= 0 && d.Terminating >= 0
}

func (doc *treeEnvelope) validGraph(scope DeploymentScope, root DeploymentState) bool {
	uids := map[string]bool{root.UID: true}
	names := map[[2]string]bool{}
	unique := func(kind, clusterID, clusterName, uid, name string) bool {
		key := [2]string{kind, name}
		if clusterID != scope.ClusterID || clusterName != scope.ClusterName || uid == "" || uids[uid] || !observerconfig.Name(name) || names[key] {
			return false
		}
		uids[uid], names[key] = true, true
		return true
	}
	sets := make(map[string]string, len(doc.ReplicaSets))
	for _, rs := range doc.ReplicaSets {
		if rs.Kind != "ReplicaSet" || !unique(rs.Kind, rs.ClusterID, rs.ClusterName, rs.UID, rs.Name) || rs.DeploymentName != root.Name ||
			rs.DeploymentUID != root.UID || rs.Replicas < 0 || rs.ReadyReplicas < 0 || rs.AvailableReplicas < 0 {
			return false
		}
		sets[rs.UID] = rs.Name
	}
	runtime := make(map[string]ObservedPod, len(doc.Pods))
	for _, p := range doc.Root.Rollout.Pods {
		runtime[p.Name] = p
	}
	for _, p := range doc.Pods {
		sample, ok := runtime[p.Name]
		if p.Kind != "Pod" || !unique(p.Kind, p.ClusterID, p.ClusterName, p.UID, p.Name) || p.DeploymentName != root.Name ||
			p.DeploymentUID != root.UID || p.ReplicaSetName == "" || sets[p.ReplicaSetUID] != p.ReplicaSetName ||
			!ok || sample.Ready != p.Ready || sample.Terminating != p.Deleting || sample.Image != p.Image || sample.Restarts != p.Restarts ||
			p.Restarts < 0 || (p.Ready && p.Deleting) {
			return false
		}
	}
	for _, s := range doc.Services {
		if s.Kind != "Service" || !unique(s.Kind, s.ClusterID, s.ClusterName, s.UID, s.Name) || !slices.Contains(s.DeploymentNames, root.Name) {
			return false
		}
		seen := map[string]bool{}
		for _, d := range s.DeploymentNames {
			if !scope.target(d) || seen[d] {
				return false
			}
			seen[d] = true
		}
		for _, p := range s.Ports {
			if p.Port < 1 || p.Port > 65535 || p.Protocol == "" {
				return false
			}
		}
	}
	return true
}
