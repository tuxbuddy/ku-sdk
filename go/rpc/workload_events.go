package rpc

import (
	"context"
	"encoding/json"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
)

// WorkloadEvents identifies the live Deployment even if Events is empty.
// Compare DeploymentUID with the displayed tree before attaching any events.
// SyncedAt and ObservedAt are Unix seconds on the server clock.
type WorkloadEvents struct {
	ClusterID     string             `json:"clusterId"`
	ClusterName   string             `json:"clusterName"`
	Namespace     string             `json:"namespace"`
	Name          string             `json:"name"`
	DeploymentUID string             `json:"deploymentUID"`
	Container     string             `json:"container"`
	SyncedAt      int64              `json:"syncedAt"`
	ObservedAt    int64              `json:"observedAt"`
	Events        []EventObservation `json:"events"`
}

// GetWorkloadEvents reads one target with the events grant. It requires the
// server's workloadevents extension. It never fetches a tree or falls back
// to a different credential. Messages can contain application data.
func (o *DeploymentObserver) GetWorkloadEvents(ctx context.Context, name string) (out *WorkloadEvents, err error) {
	if o == nil || o.reader == nil {
		return nil, kubuddy.ErrBadRequest
	}
	start := time.Now()
	shared := false
	defer func() { o.onRead.finish("GetWorkloadEvents", start, shared, err) }()
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if !o.scope.target(name) {
		return nil, kubuddy.ErrBadRequest
	}
	scope, token, err := readObserverCredential(o.file, o.scope)
	if err != nil {
		return nil, err
	}
	if o.allowCluster != nil && !o.allowCluster(scope.ClusterID, scope.ClusterName) {
		return nil, ErrInvalidCredential
	}
	page, shared, err := o.readAggregate(ctx, scope, token, name, "workloadevents")
	if err != nil {
		return nil, err
	}
	out, err = decodeWorkloadEvents(page, scope, name)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return out, err
}

func decodeWorkloadEvents(page *ListK8sObjectsResp, scope DeploymentScope, name string) (*WorkloadEvents, error) {
	if page == nil || page.PageNum != 1 || page.PageSize != 1 || page.Total != 1 || len(page.List) != 1 {
		return nil, ErrInvalidResponse
	}
	item := page.List[0]
	var doc struct {
		Schema int `json:"schema"`
		WorkloadEvents
	}
	if item == nil || item.DeleteTime != "" || item.Id == "" || item.ClusterId != scope.ClusterID || item.ClusterName != scope.ClusterName ||
		len(item.PayloadJson) > 2<<20 || json.Unmarshal([]byte(item.PayloadJson), &doc) != nil || doc.Schema != 1 ||
		doc.ClusterID != scope.ClusterID || doc.ClusterName != scope.ClusterName || doc.Namespace != scope.Namespace || doc.Name != name ||
		doc.Container != scope.Targets[name] || doc.DeploymentUID != item.Id || doc.SyncedAt <= 0 || doc.ObservedAt <= 0 ||
		doc.Events == nil || len(doc.Events) > int(MaxObserverResourceItems) {
		return nil, ErrInvalidResponse
	}
	seen := make(map[string]bool, len(doc.Events))
	for i := range doc.Events {
		e := &doc.Events[i]
		if e.Kind != "Event" || e.ClusterID != scope.ClusterID || e.ClusterName != scope.ClusterName || e.Name == "" || e.UID == "" || seen[e.UID] ||
			e.DeploymentUID != doc.DeploymentUID || e.DeploymentName != name || e.InvolvedUID == "" || e.InvolvedName == "" ||
			e.Count < 0 || len(e.Message) > 4096 {
			return nil, ErrInvalidObservation
		}
		switch e.InvolvedKind {
		case "Deployment":
			if e.InvolvedUID != doc.DeploymentUID || e.InvolvedName != name {
				return nil, ErrInvalidObservation
			}
		case "Pod", "ReplicaSet":
			if e.InvolvedUID == doc.DeploymentUID {
				return nil, ErrInvalidObservation
			}
		default:
			return nil, ErrInvalidObservation
		}
		seen[e.UID] = true
	}
	return &doc.WorkloadEvents, nil
}
