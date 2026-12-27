package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

type planMap = map[string]any
type scriptedPlan struct {
	mode    string
	applies atomic.Int32
	calls   atomic.Int32
}

func (f *scriptedPlan) CallToolJSON(_ context.Context, op string, input, out any) error {
	f.calls.Add(1)
	raw, err := json.Marshal(input)
	if err != nil {
		return err
	}
	var args planMap
	if err = json.Unmarshal(raw, &args); err != nil {
		return err
	}
	if op != "create_plan" && args["planId"] != "p1" {
		return errors.New("plan mismatch")
	}
	step := planMap{"stepId": "s1", "tool": "patch_k8s", "approved": true, "dryRun": false, "status": "PENDING"}
	res := planMap{"planId": "p1"}
	switch op {
	case "create_plan":
		res["taskId"] = args["taskId"]
		res["status"], res["stepCount"] = "CREATED", 0
		if f.mode == "task" {
			res["taskId"] = "other"
		}
	case "append_step_to_plan":
		if args["tool"] != "patch_k8s" || args["args"] == nil {
			return ErrPlanInput
		}
		res["stepId"], res["accepted"], res["stepCount"], res["status"] = "s1", true, 1, "PENDING"
		res["dryRunStatusCode"], res["dryRunUnsupported"] = 200, false
		if f.mode == "preflight" {
			res["accepted"] = false
		}
		if f.mode == "no-dry-run" {
			res["dryRunUnsupported"] = true
		}
		if f.mode == "missing-preflight" {
			delete(res, "dryRunUnsupported")
		}
	case "finalize_plan":
		res["status"], res["stepCount"] = "PENDING", 1
		if f.mode == "foreign" {
			res["planId"] = "other"
		}
	case "await_plan_result":
		res["status"], res["latestSeq"] = "APPROVED", 4
		res["approvalToken"] = "do-not-forward"
		res["steps"] = []planMap{step}
		switch f.mode {
		case "rejected":
			res["status"] = "REJECTED"
		case "expired":
			res["status"] = "EXPIRED"
		case "wrong-step":
			step["stepId"] = "foreign"
		case "wrong-tool":
			step["tool"] = "apply_k8s"
		case "not-approved":
			step["approved"] = false
		case "missing-dryRun":
			delete(step, "dryRun")
		case "dry":
			step["dryRun"] = true
		case "extra":
			res["steps"] = []planMap{step, step}
		case "busy":
			res["busy"] = true
		case "backwards":
			res["latestSeq"] = 0
		}
	case "apply_plan_after_approval":
		f.applies.Add(1)
		if args["taskId"] != "task-1" || args["approvalToken"] != nil {
			return errors.New("unexpected arguments")
		}
		step["status"] = "APPLIED"
		res["steps"] = []planMap{step}
		res["success"], res["applying"], res["alreadyApplied"] = true, false, false
		res["applied"], res["skipped"], res["failed"], res["planStatus"] = 1, 0, 0, "APPLIED"
		switch f.mode {
		case "lost":
			return errors.New("secret transport data")
		case "terminal":
			res["alreadyApplied"] = true
		case "running":
			res["applying"] = true
		case "partial":
			res["planStatus"] = "PARTIAL_APPLIED"
		case "skipped":
			res["skipped"] = 1
		case "missing":
			delete(res, "failed")
		case "changed":
			step["stepId"] = "foreign"
		}
	default:
		return ErrPlanInput
	}
	raw, err = json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}
func testDraft(ctx context.Context, f *scriptedPlan) (*Plan, error) {
	p, err := CreatePlan(ctx, f, PlanDraft{TaskID: "task-1", Description: "deploy"})
	if err != nil {
		return nil, err
	}
	if _, err = p.AppendStep(ctx, PlanStep{Tool: "patch_k8s", Description: "patch", Args: planMap{"clusterId": "one"}}); err != nil {
		return p, err
	}
	if err = p.Finalize(ctx); err != nil {
		return p, err
	}
	return p, p.WaitForApproval(ctx)
}

func TestPlanGatesAndUnconfirmedResults(t *testing.T) {
	for _, mode := range []string{"task", "foreign", "preflight", "no-dry-run", "missing-preflight", "rejected", "expired", "wrong-step", "wrong-tool", "not-approved", "missing-dryRun", "dry", "extra", "busy"} {
		t.Run(mode, func(t *testing.T) {
			f := &scriptedPlan{mode: mode}
			p, err := testDraft(t.Context(), f)
			if err == nil {
				t.Fatal("accepted invalid review")
			}
			if _, err := p.ApplyAfterApproval(t.Context()); !errors.Is(err, ErrPlanState) || f.applies.Load() != 0 {
				t.Fatal("applied without approval", err)
			}
		})
	}
	for _, mode := range []string{"lost", "terminal", "running", "partial", "missing", "skipped", "changed"} {
		t.Run(mode, func(t *testing.T) {
			f := &scriptedPlan{mode: mode}
			p, err := testDraft(t.Context(), f)
			if err != nil {
				t.Fatal(err)
			}
			if result, err := p.ApplyAfterApproval(t.Context()); !errors.Is(err, ErrPlanUnconfirmed) || result != nil || strings.Contains(err.Error(), "secret") {
				t.Fatal("invalid receipt", err)
			}
			if _, err := p.ApplyAfterApproval(t.Context()); !errors.Is(err, ErrPlanState) || f.applies.Load() != 1 {
				t.Fatal("repeated apply")
			}
		})
	}
}

func TestPlanCopiesAllowOneApply(t *testing.T) {
	f := &scriptedPlan{}
	p, err := testDraft(t.Context(), f)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var ok atomic.Int32
	for range 8 {
		copyPlan := *p
		wg.Go(func() {
			res, err := copyPlan.ApplyAfterApproval(t.Context())
			if err == nil && res.Applied == 1 && res.PlanID == "p1" {
				ok.Add(1)
			} else if !errors.Is(err, ErrPlanState) {
				t.Errorf("unexpected apply: %v", err)
			}
		})
	}
	wg.Wait()
	if ok.Load() != 1 || f.applies.Load() != 1 {
		t.Fatal("unexpected execution count")
	}
}

func TestPlanStateAndCursor(t *testing.T) {
	f := &scriptedPlan{}
	if _, err := CreatePlan(t.Context(), f, PlanDraft{TaskID: "bad id", Description: "x"}); !errors.Is(err, ErrPlanInput) {
		t.Fatal(err)
	}
	p, err := CreatePlan(t.Context(), f, PlanDraft{TaskID: "task-1", Description: "plan"})
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Finalize(t.Context()); !errors.Is(err, ErrPlanState) {
		t.Fatal(err)
	}
	if _, err = p.AppendStep(t.Context(), PlanStep{Tool: "get_k8s", Description: "bad", Args: planMap{"x": true}}); !errors.Is(err, ErrPlanInput) {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err = p.ApplyAfterApproval(ctx); !errors.Is(err, context.Canceled) || f.calls.Load() != 1 {
		t.Fatal("canceled operation sent")
	}
	f.mode = "backwards"
	if _, err := awaitResult(t.Context(), f, "p1", 4, 1); !errors.Is(err, ErrPlanResponse) {
		t.Fatal("backwards cursor")
	}
}

func TestPlanReadStatusRedactsToken(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage
			Method string
			Params struct{ Name string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		var result any
		switch req.Method {
		case "initialize":
			w.Header().Set(SessionIDHeader, "reader")
			result = planMap{"protocolVersion": ProtocolVersion}
		case "notifications/initialized":
			w.WriteHeader(http.StatusAccepted)
			return
		case "tools/call":
			if req.Params.Name != "get_plan_approve_status" && req.Params.Name != "await_plan_result" {
				t.Error("unexpected write on read path")
			}
			result = planMap{"content": []planMap{{"type": "text", "text": `{"planId":"p1","status":"APPROVED","approvalToken":"sensitive","totalCount":1,"steps":[{"stepId":"s1","tool":"patch_k8s","approved":true,"status":"PENDING","dryRun":false}]}`}}}
		default:
			t.Error("unexpected request")
		}
		if err := json.NewEncoder(w).Encode(planMap{"jsonrpc": "2.0", "id": req.ID, "result": result}); err != nil {
			t.Error(err)
		}
	}))
	defer srv.Close()
	c := newMCPTestClient(t, srv)
	for _, read := range []func() (*PlanStatus, error){
		func() (*PlanStatus, error) { return c.GetPlanStatus(t.Context(), "p1") },
		func() (*PlanStatus, error) { return c.AwaitPlanResult(t.Context(), "p1", 0, 1) },
	} {
		status, err := read()
		if err != nil || status.Status != "APPROVED" || len(status.Steps) != 1 {
			t.Fatal(err)
		}
		raw, err := json.Marshal(status)
		if err != nil || strings.Contains(string(raw), "sensitive") || strings.Contains(string(raw), "approvalToken") {
			t.Fatal("approval token escaped")
		}
	}
}
