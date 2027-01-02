package rpc

import (
	"context"
	"errors"
	"strings"
	"testing"

	kubuddy "github.com/tuxbuddy/kubuddy-sdk/go"
)

const (
	liveDeploymentJSON = `{"schema":1,"clusterId":"cluster-1","clusterName":"example","observedAt":1800000000,"deployment":{"kind":"Deployment","apiVersion":"apps/v1","metadata":{"name":"api","namespace":"web","uid":"dep-live-1","resourceVersion":"51","generation":7},"spec":{"replicas":3,"paused":false,"template":{"spec":{"containers":[{"name":"app","image":"demo:v1"}],"imagePullSecrets":[{"name":"regcred"}]}}},"status":{"observedGeneration":7,"replicas":3,"readyReplicas":3,"availableReplicas":3,"updatedReplicas":3,"unavailableReplicas":0}}}`
	liveConfigMapJSON  = `{"schema":1,"clusterId":"cluster-1","clusterName":"example","observedAt":1800000000,"configMap":{"kind":"ConfigMap","apiVersion":"v1","metadata":{"name":"nexus-dev-preview","namespace":"web","uid":"cm-1","resourceVersion":"9"},"data":{"preview.json":"{}","note":"keep"}}}`
)

func livePage(uid, payload string) *ListK8sObjectsResp {
	return &ListK8sObjectsResp{PageNum: 1, PageSize: 1, Total: 1, List: []*K8sCacheItem{observerItem(uid, payload)}}
}

func TestGetLiveDeployment(t *testing.T) {
	var calls int
	o := newResourceObserver(t, func(ctx context.Context, q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		calls++
		if key, err := observerCredential(ctx); err != nil || key != testToken("a") {
			t.Fatal("wrong credential")
		}
		if q.GetClusterId() != "cluster-1" || q.GetApiGroup() != "apps" || q.GetResource() != "deployments" ||
			q.GetName() != "api" || q.GetPageNum() != 1 || q.GetPageSize() != 1 {
			t.Fatalf("unexpected live deployment request: %+v", q)
		}
		return livePage("dep-live-1", liveDeploymentJSON), nil
	})
	obs, err := o.GetLiveDeployment(t.Context(), "api")
	if err != nil {
		t.Fatal(err)
	}
	d := obs.Deployment
	if obs.Schema != 1 || obs.ClusterID != "cluster-1" || obs.ClusterName != "example" || obs.ObservedAt != 1800000000 ||
		d.Kind != "Deployment" || d.APIVersion != "apps/v1" || d.Metadata.UID != "dep-live-1" ||
		d.Metadata.ResourceVersion != "51" || d.Metadata.Generation != 7 || d.Spec.Replicas == nil || *d.Spec.Replicas != 3 ||
		d.Spec.Paused || len(d.Spec.Template.Spec.Containers) != 1 || d.Spec.Template.Spec.Containers[0].Name != "app" ||
		d.Spec.Template.Spec.Containers[0].Image != "demo:v1" || len(d.Spec.Template.Spec.ImagePullSecrets) != 1 ||
		d.Spec.Template.Spec.ImagePullSecrets[0].Name != "regcred" || d.Status.ObservedGeneration != 7 || d.Status.ReadyReplicas != 3 {
		t.Fatalf("unexpected live deployment: %+v", obs)
	}
	before := calls
	if _, err = o.GetLiveDeployment(t.Context(), "other"); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatalf("unlisted target accepted: %v", err)
	}
	if calls != before {
		t.Fatal("called server for an unlisted target")
	}

	// Invalid responses must be rejected without partial acceptance.
	for name, page := range map[string]*ListK8sObjectsResp{
		"id mismatch":     livePage("other", liveDeploymentJSON),
		"wrong namespace": livePage("dep-live-1", strings.Replace(liveDeploymentJSON, `"namespace":"web"`, `"namespace":"prod"`, 1)),
		"wrong container": livePage("dep-live-1", strings.Replace(liveDeploymentJSON, `"name":"app"`, `"name":"sidecar"`, 1)),
		"missing rv":      livePage("dep-live-1", strings.Replace(liveDeploymentJSON, `,"resourceVersion":"51"`, "", 1)),
		"wrong schema":    livePage("dep-live-1", strings.Replace(liveDeploymentJSON, `"schema":1`, `"schema":2`, 1)),
		"two pages":       &ListK8sObjectsResp{PageNum: 1, PageSize: 1, Total: 2, List: []*K8sCacheItem{observerItem("dep-live-1", liveDeploymentJSON)}},
	} {
		bad := newResourceObserver(t, func(context.Context, *ListK8sObjectsReq) (*ListK8sObjectsResp, error) { return page, nil })
		if _, err = bad.GetLiveDeployment(t.Context(), "api"); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
}

func TestGetConfigMap(t *testing.T) {
	var calls int
	o := newResourceObserver(t, func(ctx context.Context, q *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		calls++
		if q.GetClusterId() != "cluster-1" || q.GetApiGroup() != "" || q.GetResource() != "configmaps" ||
			q.GetName() != "nexus-dev-preview" || q.GetPageNum() != 1 || q.GetPageSize() != 1 {
			t.Fatalf("unexpected configmap request: %+v", q)
		}
		return livePage("cm-1", liveConfigMapJSON), nil
	})
	obs, err := o.GetConfigMap(t.Context(), "nexus-dev-preview")
	if err != nil {
		t.Fatal(err)
	}
	if obs.Schema != 1 || obs.ClusterID != "cluster-1" || obs.ClusterName != "example" || obs.ObservedAt != 1800000000 ||
		obs.ConfigMap.Kind != "ConfigMap" || obs.ConfigMap.APIVersion != "v1" || obs.ConfigMap.Metadata.UID != "cm-1" ||
		obs.ConfigMap.Metadata.ResourceVersion != "9" || obs.ConfigMap.Metadata.Namespace != "web" ||
		obs.ConfigMap.Metadata.Name != "nexus-dev-preview" || obs.ConfigMap.Data["preview.json"] != "{}" ||
		obs.ConfigMap.Data["note"] != "keep" {
		t.Fatalf("unexpected configmap observation: %+v", obs)
	}
	if _, err = o.GetConfigMap(t.Context(), "Bad_Name"); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatalf("invalid name accepted: %v", err)
	}

	// Optional local pin restricts names before the RPC is sent.
	pinned := newResourceObserver(t, func(context.Context, *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		t.Fatal("server called for name outside local pin")
		return nil, nil
	})
	pinned.scope.ConfigMaps = []string{"nexus-dev-preview"}
	before := calls
	if _, err = pinned.GetConfigMap(t.Context(), "other"); !errors.Is(err, kubuddy.ErrBadRequest) {
		t.Fatalf("pinned name mismatch accepted: %v", err)
	}
	if calls != before {
		t.Fatal("unexpected server call")
	}

	for name, page := range map[string]*ListK8sObjectsResp{
		"wrong name":      livePage("cm-1", strings.Replace(liveConfigMapJSON, `"name":"nexus-dev-preview"`, `"name":"other"`, 1)),
		"wrong namespace": livePage("cm-1", strings.Replace(liveConfigMapJSON, `"namespace":"web"`, `"namespace":"kube-system"`, 1)),
		"uid mismatch":    livePage("cm-2", liveConfigMapJSON),
		"null data":       livePage("cm-1", strings.Replace(liveConfigMapJSON, `"data":{"preview.json":"{}","note":"keep"}`, `"data":null`, 1)),
		"wrong kind":      livePage("cm-1", strings.Replace(liveConfigMapJSON, `"kind":"ConfigMap"`, `"kind":"Secret"`, 1)),
	} {
		bad := newResourceObserver(t, func(context.Context, *ListK8sObjectsReq) (*ListK8sObjectsResp, error) { return page, nil })
		if _, err = bad.GetConfigMap(t.Context(), "nexus-dev-preview"); !errors.Is(err, ErrInvalidResponse) {
			t.Fatalf("%s accepted: %v", name, err)
		}
	}
}
