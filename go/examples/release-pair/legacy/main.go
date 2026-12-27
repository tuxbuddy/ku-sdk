// A loopback-only consumer for the phase-A fixture. Never prints credentials or payloads.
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
	"github.com/yi-nology/kubuddy-sdk/go/rpc"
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
	if err != nil || port < 1 || port > 65535 || id == "" || cluster == "" || root == "" || setUID == "" || pod == "" || len(os.Args) != 2 {
		return fmt.Errorf("set the six PAIR variables and choose reader or observer")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	service := nns.New(nns.WithStaticInstances(rpc.DiscoveryName, []registry.Instance{
		{Service: rpc.DiscoveryName, IP: "127.0.0.1", Port: port, Weight: 1},
	}))
	defer service.Close(context.Background())
	switch os.Args[1] {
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
		items, err := reader.ListDeployments(ctx, query)
		if err != nil {
			return failure("ListDeployments", err)
		}
		if len(items) != 1 || items[0].UID != root || items[0].Name != "panel-api" || items[0].Container != "app" {
			return fmt.Errorf("unexpected legacy deployment projection")
		}
		fmt.Println("legacy ListDeployments matched the root and selected container")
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
		sets, err := observer.ListReplicaSets(ctx, rpc.ObserverResourceQuery{})
		if err != nil {
			return failure("ListReplicaSets", err)
		}
		pods, err := observer.ListPods(ctx, rpc.ObserverResourceQuery{})
		if err != nil {
			return failure("ListPods", err)
		}
		if len(sets.List) != 1 || len(pods.List) != 1 || sets.List[0].DeploymentUID != root ||
			sets.List[0].UID != setUID || pods.List[0].UID != pod {
			return fmt.Errorf("legacy resource UID mismatch")
		}
		owner := pods.List[0].ReplicaSetUID
		if owner == "" {
			// 0.5.5 omits the Pod owner UID. Never infer the missing edge from the object name.
			fmt.Println("legacy ReplicaSet and Pod UIDs matched separately; owner UID unavailable")
			return nil
		}
		if owner != setUID {
			return fmt.Errorf("legacy Pod owner mismatch")
		}
		fmt.Println("legacy ReplicaSet and Pod UIDs and owner matched")
	default:
		return fmt.Errorf("choose reader or observer")
	}
	return nil
}
