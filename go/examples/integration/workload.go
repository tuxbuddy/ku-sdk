package integration

import (
	"context"
	"time"

	"github.com/yi-nology/kubuddy-sdk/go/rpc"
)

// InspectWorkload needs a server with the workloadtrees extension. Use
// tree.ReplicaSets for retained revisions. Read events separately when the
// view is opened, and match their deployment UID before displaying them.
func InspectWorkload(ctx context.Context, observer *rpc.DeploymentObserver, name string) (*rpc.WorkloadTree, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	tree, err := observer.GetWorkloadTree(ctx, name)
	if err != nil {
		return nil, err
	}
	// Render Health.State and both timestamps even when the sample is stale.
	// A matched result alone does not authorize a change.
	return tree, nil
}

// TargetImage selects a single named container. Obtain clusterUID from
// Cluster.Metadata.UID. An inventory observation comes from cache.
func TargetImage(ctx context.Context, reader *rpc.Reader, clusterUID, namespace, workload, container string) (string, error) {
	state, err := reader.GetDeployment(ctx, rpc.DeploymentQuery{ClusterID: clusterUID, Namespace: namespace, Name: workload, Container: container})
	if err != nil {
		return "", err
	}
	return state.Image, nil
}
