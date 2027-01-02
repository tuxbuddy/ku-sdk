package integration

import (
	"context"
	"time"

	"github.com/tuxbuddy/kubuddy-sdk/go/rpc"
)

// ReadPreviewInputs reads one target Deployment and one whitelisted ConfigMap
// directly from the apiserver. Compare the returned UID, resourceVersion and
// generation with the snapshot you are about to display before rendering it.
// Only display the ConfigMap keys you expect for that name.
func ReadPreviewInputs(ctx context.Context, observer *rpc.DeploymentObserver, deployment, configMap string) (*rpc.LiveDeploymentObservation, *rpc.ConfigMapObservation, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	dep, err := observer.GetLiveDeployment(ctx, deployment)
	if err != nil {
		return nil, nil, err
	}
	cm, err := observer.GetConfigMap(ctx, configMap)
	if err != nil {
		return nil, nil, err
	}
	return dep, cm, nil
}
