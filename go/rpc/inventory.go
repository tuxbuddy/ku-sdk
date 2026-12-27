package rpc

import (
	"context"
	"encoding/json"
	"sort"
	"strings"
	"time"

	kubuddy "github.com/yi-nology/kubuddy-sdk/go"
	"github.com/yi-nology/kubuddy-sdk/go/internal/observerconfig"
)

// NamespaceSummary contains only cluster-local namespace identity and phase.
type NamespaceSummary struct {
	UID       string     `json:"uid"`
	Name      string     `json:"name"`
	Phase     string     `json:"phase"`
	CreatedAt *time.Time `json:"createdAt,omitempty"`
}

// NodeSummary contains the fields used for scheduling and capacity displays.
// CPU and memory use Kubernetes quantity syntax. Labels may be operator-defined.
type NodeSummary struct {
	UID               string            `json:"uid"`
	Name              string            `json:"name"`
	Labels            map[string]string `json:"labels"`
	CreatedAt         *time.Time        `json:"createdAt,omitempty"`
	Status            string            `json:"status"`
	KubeletVersion    string            `json:"kubeletVersion"`
	OSImage           string            `json:"osImage"`
	KernelVersion     string            `json:"kernelVersion"`
	AllocatableCPU    string            `json:"allocatableCPU"`
	AllocatableMemory string            `json:"allocatableMemory"`
	Unschedulable     bool              `json:"unschedulable"`
}

type inventoryObject struct {
	Kind       string `json:"kind"`
	APIVersion string `json:"apiVersion"`
	Metadata   struct {
		UID               string            `json:"uid"`
		Name              string            `json:"name"`
		Namespace         string            `json:"namespace"`
		CreationTimestamp *time.Time        `json:"creationTimestamp"`
		DeletionTimestamp *time.Time        `json:"deletionTimestamp"`
		Labels            map[string]string `json:"labels"`
	} `json:"metadata"`
	Spec struct {
		Unschedulable bool `json:"unschedulable"`
	} `json:"spec"`
	Status struct {
		Phase       string                                                  `json:"phase"`
		Conditions  []struct{ Type, Status string }                         `json:"conditions"`
		NodeInfo    struct{ KubeletVersion, OSImage, KernelVersion string } `json:"nodeInfo"`
		Allocatable struct{ CPU, Memory string }                            `json:"allocatable"`
	} `json:"status"`
}

func validInventoryCluster(id string) bool {
	return id != "" && len(id) <= 128 && !hasSpaceOrControl(id) && !strings.ContainsAny(id, "/*?")
}

// inventory collects a complete, stably ordered result. Visible page shifts,
// duplicate identities and conflicting cluster names invalidate the result.
func inventory[T any](ctx context.Context, r *Reader, clusterID, kind string, project func(inventoryObject) (T, error)) ([]T, error) {
	if err := r.validate(ctx); err != nil {
		return nil, err
	}
	if !validInventoryCluster(clusterID) {
		return nil, kubuddy.ErrBadRequest
	}
	q := ObjectQuery{ClusterID: clusterID, Resource: strings.ToLower(kind) + "s", OrderBy: "name", SortOrder: "asc", PageSize: 100}
	names, uids := map[string]bool{}, map[string]bool{}
	result := make([]T, 0)
	clusterName := ""
	for item, err := range r.IterK8sObjects(ctx, q) {
		if err != nil {
			return nil, err
		}
		var obj inventoryObject
		if json.Unmarshal(item.Data, &obj) != nil || obj.Kind != kind || obj.APIVersion != "v1" || item.DeleteTime != nil ||
			item.ClusterName == "" || (clusterName != "" && clusterName != item.ClusterName) {
			return nil, ErrInvalidResponse
		}
		clusterName = item.ClusterName
		m := obj.Metadata
		if m.UID == "" || m.Namespace != "" || !observerconfig.Name(m.Name) || uids[m.UID] || names[m.Name] {
			return nil, ErrInvalidResponse
		}
		names[m.Name], uids[m.UID] = true, true
		if m.DeletionTimestamp != nil {
			continue
		}
		v, err := project(obj)
		if err != nil {
			return nil, err
		}
		result = append(result, v)
	}
	return result, nil
}

// ListNamespaces reads every active namespace of exactly one cluster UID.
func (r *Reader) ListNamespaces(ctx context.Context, clusterID string) (items []NamespaceSummary, err error) {
	if r != nil {
		start := time.Now()
		defer func() { r.onRead.finish("ListNamespaces", start, false, err) }()
	}
	items, err = inventory(ctx, r, clusterID, "Namespace", func(obj inventoryObject) (NamespaceSummary, error) {
		m := obj.Metadata
		if !observerconfig.Label(m.Name) {
			return NamespaceSummary{}, ErrInvalidResponse
		}
		return NamespaceSummary{UID: m.UID, Name: m.Name, CreatedAt: m.CreationTimestamp, Phase: obj.Status.Phase}, nil
	})
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, err
}

// ListNodes reads all active nodes. A missing Ready condition remains Unknown.
func (r *Reader) ListNodes(ctx context.Context, clusterID string) (items []NodeSummary, err error) {
	if r != nil {
		start := time.Now()
		defer func() { r.onRead.finish("ListNodes", start, false, err) }()
	}
	items, err = inventory(ctx, r, clusterID, "Node", projectNode)
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items, err
}

func projectNode(obj inventoryObject) (NodeSummary, error) {
	m, status := obj.Metadata, "Unknown"
	found := false
	for _, condition := range obj.Status.Conditions {
		if condition.Type != "Ready" {
			continue
		}
		if found {
			return NodeSummary{}, ErrInvalidResponse
		}
		found = true
		switch condition.Status {
		case "True":
			status = "Ready"
		case "False":
			status = "NotReady"
		case "Unknown":
		default:
			return NodeSummary{}, ErrInvalidResponse
		}
	}
	if m.Labels == nil {
		m.Labels = map[string]string{}
	}
	info, alloc := obj.Status.NodeInfo, obj.Status.Allocatable
	return NodeSummary{UID: m.UID, Name: m.Name, Labels: m.Labels, CreatedAt: m.CreationTimestamp, Status: status,
		Unschedulable: obj.Spec.Unschedulable, KubeletVersion: info.KubeletVersion, OSImage: info.OSImage, KernelVersion: info.KernelVersion,
		AllocatableCPU: alloc.CPU, AllocatableMemory: alloc.Memory}, nil
}
