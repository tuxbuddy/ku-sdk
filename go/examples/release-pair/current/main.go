// A loopback-only consumer for isolated trials. Never prints credentials or raw payloads.
package main

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

	nns "github.com/oekit/nns/client"
	"github.com/oekit/registry"
	"github.com/tuxbuddy/kubuddy-sdk/go/rpc"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func failure(step string, err error) error {
	return fmt.Errorf("%s failed (rpc code %d, %T)", step, rpc.Code(err), err)
}

func run() error {
	port, err := strconv.Atoi(os.Getenv("PAIR_RPC_PORT"))
	id, cluster := os.Getenv("PAIR_CLUSTER_ID"), os.Getenv("PAIR_CLUSTER_NAME")
	setUID := os.Getenv("PAIR_SET_UID")
	root, pod := os.Getenv("PAIR_ROOT_UID"), os.Getenv("PAIR_POD_UID")
	if err != nil || port < 1 || port > 65535 || id == "" || cluster == "" || len(os.Args) != 2 {
		return fmt.Errorf("set the endpoint, registration and one consumer mode")
	}
	if os.Args[1] != "snapshot" && (root == "" || setUID == "" || pod == "") {
		return fmt.Errorf("set the three expected UIDs for the phase-A fixture")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	service := nns.New(nns.WithStaticInstances(rpc.DiscoveryName, []registry.Instance{
		{Service: rpc.DiscoveryName, IP: "127.0.0.1", Port: port, Weight: 1},
	}))
	defer service.Close(context.Background())
	switch os.Args[1] {
	case "snapshot":
		return snapshot(ctx, service, id, cluster)
	case "reader":
		key, err := os.ReadFile(os.Getenv("PAIR_READER_FILE"))
		if err != nil {
			return fmt.Errorf("cannot read the machine key file")
		}
		token := strings.TrimSpace(string(key))
		if token == "" || strings.HasPrefix(token, "obs-") || strings.HasPrefix(token, "{") {
			return fmt.Errorf("expected a separate AK.SK file")
		}
		reader, err := rpc.NewReader(service, rpc.WithAccessKeyToken(token), rpc.WithRPCTimeout(20*time.Second))
		if err != nil {
			return failure("reader", err)
		}
		query := rpc.DeploymentQuery{ClusterID: id, Namespace: "phase-a", Name: "panel-api", Container: "app"}
		items, err := reader.ListDeploymentSummaries(ctx, query)
		if err != nil {
			return failure("ListDeploymentSummaries", err)
		}
		if len(items) != 1 || items[0].UID != root || items[0].Name != "panel-api" || len(items[0].Containers) != 2 {
			return fmt.Errorf("unexpected deployment summary")
		}
		names := map[string]bool{}
		for _, c := range items[0].Containers {
			names[c.Name] = c.Image != ""
		}
		if !names["app"] || !names["helper"] {
			return fmt.Errorf("incomplete container list")
		}
		fmt.Println("current ListDeploymentSummaries matched the root and both containers")
	case "observer":
		file := os.Getenv("PAIR_OBSERVER_FILE")
		if file == "" {
			return fmt.Errorf("missing observer file")
		}
		observer, err := rpc.NewDeploymentObserver(service, rpc.ObserverConfig{
			CredentialFile: file, RPCTimeout: 20 * time.Second,
			Scope: rpc.DeploymentScope{ClusterID: id, ClusterName: cluster, Namespace: "phase-a", Targets: map[string]string{"panel-api": "app"}},
		})
		if err != nil {
			return failure("observer", err)
		}
		tree, err := observer.GetWorkloadTree(ctx, "panel-api")
		if err != nil {
			return failure("GetWorkloadTree", err)
		}
		if tree.Deployment.UID != root || len(tree.ReplicaSets) != 1 || len(tree.Pods) != 1 ||
			tree.ReplicaSets[0].DeploymentUID != root || tree.ReplicaSets[0].UID != setUID || tree.Pods[0].UID != pod ||
			tree.Pods[0].ReplicaSetUID != tree.ReplicaSets[0].UID {
			return fmt.Errorf("unexpected workload ownership chain")
		}
		events, err := observer.GetWorkloadEvents(ctx, "panel-api")
		if err != nil {
			return failure("GetWorkloadEvents", err)
		}
		if events.DeploymentUID != root {
			return fmt.Errorf("different root for events")
		}
		if _, err = observer.GetWorkloadTree(ctx, "outside"); err == nil {
			return fmt.Errorf("unexpected response outside targets")
		}
		fmt.Println("current tree, Pod UID and event root matched, outside target rejected")
	default:
		return fmt.Errorf("choose reader, observer or snapshot")
	}
	return nil
}
