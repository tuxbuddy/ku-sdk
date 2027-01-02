package rpc

import (
	"context"
	"encoding/json"
	"slices"
	"time"

	kubuddy "github.com/tuxbuddy/kubuddy-sdk/go"
	"github.com/tuxbuddy/kubuddy-sdk/go/internal/observerconfig"
)

const (
	maxLiveDeploymentBytes = 2 << 20
	maxConfigMapBytes      = 4 << 20
)

// LiveDeploymentMetadata is the identity and version of a direct apiserver read.
type LiveDeploymentMetadata struct {
	Name              string     `json:"name"`
	Namespace         string     `json:"namespace"`
	UID               string     `json:"uid"`
	ResourceVersion   string     `json:"resourceVersion"`
	Generation        int64      `json:"generation"`
	DeletionTimestamp *time.Time `json:"deletionTimestamp,omitempty"`
}

// ObservedContainer is the configured target container from the Deployment template.
type ObservedContainer struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// ImagePullSecret is only the referenced Secret name.
type ImagePullSecret struct {
	Name string `json:"name"`
}

// LiveDeploymentPodSpec is the redacted Pod template: only the target
// container and imagePullSecrets names are returned.
type LiveDeploymentPodSpec struct {
	Containers       []ObservedContainer `json:"containers"`
	ImagePullSecrets []ImagePullSecret   `json:"imagePullSecrets,omitempty"`
}

// LiveDeploymentTemplate wraps the redacted Pod spec.
type LiveDeploymentTemplate struct {
	Spec LiveDeploymentPodSpec `json:"spec"`
}

// LiveDeploymentSpec is the direct read of metadata-relevant spec fields.
type LiveDeploymentSpec struct {
	Replicas *int32                 `json:"replicas"`
	Paused   bool                   `json:"paused"`
	Template LiveDeploymentTemplate `json:"template"`
}

// LiveDeploymentStatus is the Deployment controller status from the apiserver.
type LiveDeploymentStatus struct {
	ObservedGeneration  int64 `json:"observedGeneration"`
	Replicas            int32 `json:"replicas"`
	ReadyReplicas       int32 `json:"readyReplicas"`
	AvailableReplicas   int32 `json:"availableReplicas"`
	UpdatedReplicas     int32 `json:"updatedReplicas"`
	UnavailableReplicas int32 `json:"unavailableReplicas"`
}

// ObservedDeployment is a live, non-cached apps/v1 Deployment view.
type ObservedDeployment struct {
	Kind       string                 `json:"kind"`
	APIVersion string                 `json:"apiVersion"`
	Metadata   LiveDeploymentMetadata `json:"metadata"`
	Spec       LiveDeploymentSpec     `json:"spec"`
	Status     LiveDeploymentStatus   `json:"status"`
}

// LiveDeploymentObservation is one direct apiserver GET of an authorized
// Deployment. Callers compare UID, resourceVersion and generation themselves.
type LiveDeploymentObservation struct {
	Schema      int                `json:"schema"`
	ClusterID   string             `json:"clusterId"`
	ClusterName string             `json:"clusterName"`
	ObservedAt  int64              `json:"observedAt"`
	Deployment  ObservedDeployment `json:"deployment"`
}

// ConfigMapMetadata is the identity and version of a live ConfigMap read.
type ConfigMapMetadata struct {
	Name              string     `json:"name"`
	Namespace         string     `json:"namespace"`
	UID               string     `json:"uid"`
	ResourceVersion   string     `json:"resourceVersion"`
	DeletionTimestamp *time.Time `json:"deletionTimestamp,omitempty"`
}

// ObservedConfigMap carries Data unchanged; callers should only display the
// keys they expect for this whitelisted name.
type ObservedConfigMap struct {
	Kind       string            `json:"kind"`
	APIVersion string            `json:"apiVersion"`
	Metadata   ConfigMapMetadata `json:"metadata"`
	Data       map[string]string `json:"data"`
}

// ConfigMapObservation is one direct apiserver GET of a whitelisted ConfigMap
// in the credential's fixed namespace.
type ConfigMapObservation struct {
	Schema      int               `json:"schema"`
	ClusterID   string            `json:"clusterId"`
	ClusterName string            `json:"clusterName"`
	ObservedAt  int64             `json:"observedAt"`
	ConfigMap   ObservedConfigMap `json:"configMap"`
}

// GetLiveDeployment reads one configured target Deployment directly from the
// apiserver. It never uses the sync cache or another credential.
func (o *DeploymentObserver) GetLiveDeployment(ctx context.Context, name string) (out *LiveDeploymentObservation, err error) {
	if o != nil {
		start := time.Now()
		defer func() { o.onRead.finish("GetLiveDeployment", start, false, err) }()
	}
	if o == nil || o.reader == nil || !o.scope.target(name) {
		return nil, kubuddy.ErrBadRequest
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = o.acquire(ctx); err != nil {
		return nil, err
	}
	defer o.release()
	scope, token, err := readObserverCredential(o.file, o.scope)
	if err != nil {
		return nil, err
	}
	if o.allowCluster != nil && !o.allowCluster(scope.ClusterID, scope.ClusterName) {
		return nil, ErrInvalidCredential
	}
	group, resource := "apps", "deployments"
	page, size := int64(1), int64(1)
	clusterID := scope.ClusterID
	resp, err := o.reader.ListK8sObjects(context.WithValue(ctx, credentialKey{}, token), &ListK8sObjectsReq{
		ClusterId: &clusterID, ApiGroup: &group, Resource: &resource, Name: &name, PageNum: &page, PageSize: &size,
	})
	if err != nil {
		return nil, Classify(err)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	out, err = decodeLiveDeploymentObservation(resp, scope, name)
	return out, err
}

// GetConfigMap reads one whitelisted ConfigMap directly from the apiserver.
// The server policy enforces the name whitelist; an optional pin in
// ObserverConfig.Scope.ConfigMaps is also checked locally before the call.
func (o *DeploymentObserver) GetConfigMap(ctx context.Context, name string) (out *ConfigMapObservation, err error) {
	if o != nil {
		start := time.Now()
		defer func() { o.onRead.finish("GetConfigMap", start, false, err) }()
	}
	if o == nil || o.reader == nil || !observerconfig.Name(name) {
		return nil, kubuddy.ErrBadRequest
	}
	if len(o.scope.ConfigMaps) > 0 && !slices.Contains(o.scope.ConfigMaps, name) {
		return nil, kubuddy.ErrBadRequest
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if err = o.acquire(ctx); err != nil {
		return nil, err
	}
	defer o.release()
	scope, token, err := readObserverCredential(o.file, o.scope)
	if err != nil {
		return nil, err
	}
	if o.allowCluster != nil && !o.allowCluster(scope.ClusterID, scope.ClusterName) {
		return nil, ErrInvalidCredential
	}
	group, resource := "", "configmaps"
	page, size := int64(1), int64(1)
	clusterID := scope.ClusterID
	resp, err := o.reader.ListK8sObjects(context.WithValue(ctx, credentialKey{}, token), &ListK8sObjectsReq{
		ClusterId: &clusterID, ApiGroup: &group, Resource: &resource, Name: &name, PageNum: &page, PageSize: &size,
	})
	if err != nil {
		return nil, Classify(err)
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	out, err = decodeConfigMapObservation(resp, scope, name)
	return out, err
}

func observerSingleItem(page *ListK8sObjectsResp, scope DeploymentScope, maxBytes int) (*K8sCacheItem, bool) {
	if page == nil || page.PageNum != 1 || page.PageSize != 1 || page.Total != 1 || len(page.List) != 1 {
		return nil, false
	}
	item := page.List[0]
	if item == nil || item.DeleteTime != "" || item.Id == "" || item.ClusterId != scope.ClusterID || item.ClusterName != scope.ClusterName ||
		len(item.PayloadJson) == 0 || len(item.PayloadJson) > maxBytes {
		return nil, false
	}
	return item, true
}

func decodeLiveDeploymentObservation(page *ListK8sObjectsResp, scope DeploymentScope, name string) (*LiveDeploymentObservation, error) {
	item, ok := observerSingleItem(page, scope, maxLiveDeploymentBytes)
	if !ok {
		return nil, ErrInvalidResponse
	}
	var doc LiveDeploymentObservation
	if json.Unmarshal([]byte(item.PayloadJson), &doc) != nil || doc.Schema != 1 || doc.ClusterID != scope.ClusterID ||
		doc.ClusterName != scope.ClusterName || doc.ObservedAt <= 0 {
		return nil, ErrInvalidResponse
	}
	d := doc.Deployment
	container := scope.Targets[name]
	status := d.Status
	if d.Kind != "Deployment" || d.APIVersion != "apps/v1" || d.Metadata.Name != name || d.Metadata.Namespace != scope.Namespace ||
		d.Metadata.UID == "" || d.Metadata.UID != item.Id || d.Metadata.ResourceVersion == "" || d.Metadata.Generation <= 0 ||
		d.Spec.Replicas == nil || *d.Spec.Replicas < 0 || len(d.Spec.Template.Spec.Containers) != 1 ||
		d.Spec.Template.Spec.Containers[0].Name != container || d.Spec.Template.Spec.Containers[0].Image == "" ||
		status.ObservedGeneration < 0 || status.Replicas < 0 || status.ReadyReplicas < 0 || status.AvailableReplicas < 0 ||
		status.UpdatedReplicas < 0 || status.UnavailableReplicas < 0 {
		return nil, ErrInvalidResponse
	}
	for _, secret := range d.Spec.Template.Spec.ImagePullSecrets {
		if secret.Name == "" {
			return nil, ErrInvalidResponse
		}
	}
	return &doc, nil
}

func decodeConfigMapObservation(page *ListK8sObjectsResp, scope DeploymentScope, name string) (*ConfigMapObservation, error) {
	item, ok := observerSingleItem(page, scope, maxConfigMapBytes)
	if !ok {
		return nil, ErrInvalidResponse
	}
	var doc ConfigMapObservation
	if json.Unmarshal([]byte(item.PayloadJson), &doc) != nil || doc.Schema != 1 || doc.ClusterID != scope.ClusterID ||
		doc.ClusterName != scope.ClusterName || doc.ObservedAt <= 0 || doc.ConfigMap.Kind != "ConfigMap" ||
		doc.ConfigMap.APIVersion != "v1" || doc.ConfigMap.Metadata.Name != name || doc.ConfigMap.Metadata.Namespace != scope.Namespace ||
		doc.ConfigMap.Metadata.UID == "" || doc.ConfigMap.Metadata.UID != item.Id || doc.ConfigMap.Metadata.ResourceVersion == "" ||
		doc.ConfigMap.Data == nil {
		return nil, ErrInvalidResponse
	}
	return &doc, nil
}
