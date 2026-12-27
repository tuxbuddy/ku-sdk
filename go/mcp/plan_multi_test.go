package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
)

type multiStepCaller struct {
	steps      []StepStatus
	skip, swap bool
	attempts   int
}

func (f *multiStepCaller) CallToolJSON(_ context.Context, name string, raw, out any) error {
	res := planMap{"planId": "plan-1"}
	switch name {
	case "create_plan":
		res["taskId"], res["status"], res["stepCount"] = "release-1", "CREATED", 0
	case "append_step_to_plan":
		data, err := json.Marshal(raw)
		if err != nil {
			return err
		}
		var step PlanStep
		if err = json.Unmarshal(data, &step); err != nil {
			return err
		}
		st := StepStatus{StepRef: StepRef{StepID: step.Description, Tool: step.Tool}, Approved: true, Status: "PENDING", DryRun: new(bool)}
		f.steps = append(f.steps, st)
		res["stepId"], res["stepCount"], res["status"] = st.StepID, len(f.steps), st.Status
		res["accepted"], res["dryRunUnsupported"], res["dryRunStatusCode"] = true, false, 200
	case "finalize_plan":
		res["stepCount"], res["status"] = len(f.steps), "PENDING"
	case "await_plan_result":
		if f.skip {
			f.steps[1].Approved = false
			f.steps[1].Status = "SKIPPED"
		}
		if f.swap {
			f.steps[0], f.steps[1] = f.steps[1], f.steps[0]
		}
		res["status"], res["steps"], res["latestSeq"] = "APPROVED", f.steps, 4
	case "apply_plan_after_approval":
		f.attempts++
		for i := range f.steps {
			f.steps[i].Status = "APPLIED"
		}
		res["planStatus"], res["steps"], res["success"] = "APPLIED", f.steps, true
		res["applied"], res["failed"], res["skipped"] = len(f.steps), 0, 0
		res["applying"], res["alreadyApplied"] = false, false
	default:
		return ErrPlanInput
	}
	encoded, err := json.Marshal(res)
	if err != nil {
		return err
	}
	return json.Unmarshal(encoded, out)
}

func TestReviewBindsWholeOrderedPlan(t *testing.T) {
	for _, f := range []*multiStepCaller{{}, {skip: true}, {swap: true}} {
		ctx := t.Context()
		p, err := CreatePlan(ctx, f, PlanDraft{TaskID: "release-1", Description: "two steps"})
		if err != nil {
			t.Fatal(err)
		}
		for i, tool := range []string{"patch_k8s", "scale_workload"} {
			_, err = p.AppendStep(ctx, PlanStep{Tool: tool, Description: []string{"step-a", "step-b"}[i], Args: planMap{"name": "web"}})
			if err != nil {
				t.Fatal(err)
			}
		}
		if err = p.Finalize(ctx); err != nil {
			t.Fatal(err)
		}
		err = p.WaitForApproval(ctx)
		if f.skip || f.swap {
			if !errors.Is(err, ErrPlanDenied) {
				t.Fatalf("review error %v", err)
			}
			if _, err = p.ApplyAfterApproval(ctx); !errors.Is(err, ErrPlanState) || f.attempts != 0 {
				t.Fatal("unsafe dispatch")
			}
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		result, err := p.ApplyAfterApproval(ctx)
		if err != nil || result.Applied != 2 || len(result.Steps) != 2 || f.attempts != 1 {
			t.Fatal(err, result)
		}
	}
}
