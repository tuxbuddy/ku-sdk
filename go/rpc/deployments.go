package rpc

import (
	"context"
	"encoding/json"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
	"github.com/yi-nology/kubuddy-sdk/go/internal/observerconfig"
)

// DeploymentQuery selects cached Deployments of one cluster. Name is a
// substring for list methods and an exact name for GetDeployment. Namespace
// is checked locally as ListK8sObjects has no namespace field. Container
// selects whose image is reported. Lists default to the first container.
type DeploymentQuery struct {
	ClusterID string
	Namespace string
	Name      string
	Container string
	PageNum   int64
	PageSize  int64
}

type ContainerImage struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// DeploymentSummary adds all regular container images in template order.
// No other Pod fields, annotations or environment variables are returned.
type DeploymentSummary struct {
	DeploymentState
	CreatedAt  *time.Time       `json:"createdAt,omitempty"`
	Containers []ContainerImage `json:"containers"`
}

// ListDeployments retains the v0.8 state projection, including deleting
// objects. Use ListDeploymentSummaries for active inventory and all images.
func (r *Reader) ListDeployments(ctx context.Context, q DeploymentQuery) (items []DeploymentState, err error) {
	if r != nil {
		start := time.Now()
		defer func() { r.onRead.finish("ListDeployments", start, false, err) }()
	}
	summaries, err := r.deployments(ctx, q, false, false)
	if err != nil {
		return nil, err
	}
	items = make([]DeploymentState, len(summaries))
	for i := range summaries {
		items[i] = summaries[i].DeploymentState
	}
	return items, nil
}

// ListDeploymentSummaries reads active workloads from the given starting
// page. Repeated identities and page drift invalidate the entire result.
func (r *Reader) ListDeploymentSummaries(ctx context.Context, q DeploymentQuery) (items []DeploymentSummary, err error) {
	if r != nil {
		start := time.Now()
		defer func() { r.onRead.finish("ListDeploymentSummaries", start, false, err) }()
	}
	return r.deployments(ctx, q, true, false)
}

// GetDeployment requires an exact cluster UID, namespace, workload and
// container. An absent workload matches kubuddy.ErrNotFound. An ambiguous
// identity, a deleted object or missing container never selects a substitute.
func (r *Reader) GetDeployment(ctx context.Context, q DeploymentQuery) (item *DeploymentState, err error) {
	if r != nil {
		start := time.Now()
		defer func() { r.onRead.finish("GetDeployment", start, false, err) }()
	}
	if !observerconfig.Label(q.Namespace) || !observerconfig.Name(q.Name) || !observerconfig.Label(q.Container) || q.PageNum > 1 {
		return nil, kubuddy.ErrBadRequest
	}
	items, err := r.deployments(ctx, q, true, true)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, kubuddy.ErrNotFound
	}
	if len(items) != 1 || items[0].Image == "" || items[0].ResourceVersion == "" || items[0].Generation < 1 {
		return nil, ErrInvalidObservation
	}
	return &items[0].DeploymentState, nil
}

func (r *Reader) deployments(ctx context.Context, q DeploymentQuery, active, exact bool) ([]DeploymentSummary, error) {
	if err := r.validate(ctx); err != nil {
		return nil, err
	}
	if !validInventoryCluster(q.ClusterID) || (q.Namespace != "" && !observerconfig.Label(q.Namespace)) ||
		(q.Container != "" && !observerconfig.Label(q.Container)) {
		return nil, kubuddy.ErrBadRequest
	}
	objects := ObjectQuery{ClusterID: q.ClusterID, APIGroup: "apps", Resource: "deployments", Name: q.Name, PageNum: q.PageNum, PageSize: q.PageSize}
	if active {
		objects.OrderBy, objects.SortOrder = "name", "asc"
		if objects.PageSize == 0 {
			objects.PageSize = 100
		}
	}
	out := make([]DeploymentSummary, 0)
	seen := map[[2]string]bool{}
	uids := map[string]bool{}
	clusterName := ""
	for item, err := range r.IterK8sObjects(ctx, objects) {
		if err != nil {
			return nil, err
		}
		var d deploymentJSON
		if json.Unmarshal(item.Data, &d) != nil || !d.valid() {
			return nil, ErrInvalidObservation
		}
		m := d.Metadata
		if active {
			key := [2]string{m.Namespace, m.Name}
			if item.ClusterName == "" || (clusterName != "" && item.ClusterName != clusterName) || item.DeleteTime != nil || m.UID == "" ||
				seen[key] || uids[m.UID] || d.Kind != "Deployment" || d.APIVersion != "apps/v1" {
				return nil, ErrInvalidResponse
			}
			seen[key], uids[m.UID], clusterName = true, true, item.ClusterName
		}
		if (q.Namespace != "" && m.Namespace != q.Namespace) || (exact && m.Name != q.Name) || (active && m.DeletionTimestamp != nil) {
			continue
		}
		containers := d.Spec.Template.Spec.Containers
		name := q.Container
		if name == "" && len(containers) > 0 {
			name = containers[0].Name
		}
		if !observerconfig.Label(name) {
			return nil, ErrInvalidObservation
		}
		summary := DeploymentSummary{DeploymentState: d.state(name), CreatedAt: m.CreationTimestamp}
		if active {
			if len(containers) == 0 || summary.Desired == nil || *summary.Desired < 0 || summary.Replicas < 0 || summary.Ready < 0 || summary.Available < 0 ||
				summary.Updated < 0 || summary.Unavailable < 0 || summary.Terminating < 0 {
				return nil, ErrInvalidObservation
			}
			names := map[string]bool{}
			for _, c := range containers {
				if !observerconfig.Label(c.Name) || names[c.Name] || c.Image == "" {
					return nil, ErrInvalidObservation
				}
				names[c.Name] = true
				summary.Containers = append(summary.Containers, ContainerImage{Name: c.Name, Image: c.Image})
			}
		}
		out = append(out, summary)
	}
	return out, nil
}
