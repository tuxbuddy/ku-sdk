package rpc

import (
	"context"
	"errors"
	"slices"
	"testing"
)

func TestObserverReadHooksIncludeCanceledAndInvalidReads(t *testing.T) {
	var ops []string
	observer := testTreeObserver(t, func(_ context.Context, _ *ListK8sObjectsReq) (*ListK8sObjectsResp, error) {
		t.Error("unexpected transport call")
		return nil, ErrInvalidResponse
	})
	observer.onRead = func(s ReadStats) {
		if s.Shared || s.Duration < 0 {
			t.Error(s)
		}
		ops = append(ops, s.Operation+"/"+s.Outcome)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _ = observer.Snapshot(ctx)
	_, _ = observer.ListReplicaSets(ctx, ObserverResourceQuery{})
	_, _ = observer.ListPods(ctx, ObserverResourceQuery{})
	_, _ = observer.ListServices(ctx, ObserverResourceQuery{})
	_, _ = observer.ListEvents(ctx, ObserverResourceQuery{})
	_, _ = observer.GetWorkloadTree(ctx, "api")
	_, _ = observer.GetWorkloadHealth(ctx, "api")
	_, _ = observer.GetWorkloadEvents(ctx, "api")
	if _, err := observer.Check(t.Context(), nil, AssessmentPolicy{}); err == nil || errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	expected := []string{"Snapshot/canceled", "ListReplicaSets/canceled", "ListPods/canceled", "ListServices/canceled", "ListEvents/canceled",
		"GetWorkloadTree/canceled", "GetWorkloadHealth/canceled", "GetWorkloadEvents/canceled", "Check/bad_request"}
	if !slices.Equal(ops, expected) {
		t.Fatal(ops)
	}
}
