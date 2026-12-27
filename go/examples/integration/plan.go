package integration

import (
	"context"

	"github.com/yi-nology/kubuddy-sdk/go/mcp"
)

// SubmitPlan is the worker side of a human-reviewed change. The caller first
// validates the target and the permitted operations. Persist the plan ID
// before submitting steps, including when a later preflight might fail.
// No reviewer credential or automatic retry belongs in this process.
func SubmitPlan(ctx context.Context, client *mcp.Client, draft mcp.PlanDraft, steps []mcp.PlanStep, record func(context.Context, string) error) (*mcp.Plan, error) {
	if record == nil || len(steps) == 0 {
		return nil, mcp.ErrPlanInput
	}
	plan, err := client.CreatePlan(ctx, draft)
	if err != nil {
		return nil, err
	}
	if err = record(ctx, plan.ID()); err != nil {
		return nil, err
	}
	for _, step := range steps {
		if _, err = plan.AppendStep(ctx, step); err != nil {
			return nil, err
		}
	}
	if err = plan.Finalize(ctx); err != nil {
		return nil, err
	}
	return plan, nil
}

// CompletePlan assumes the server permits continuation after human approval.
// Give ctx a deadline. Revalidate the target and the expected image before
// applying a patch with server-side preconditions. On ErrPlanUnconfirmed
// reconcile by the recorded ID instead of running the change again.
func CompletePlan(ctx context.Context, plan *mcp.Plan, recheck func(context.Context) error) (*mcp.PlanResult, error) {
	if recheck == nil {
		return nil, mcp.ErrPlanInput
	}
	if err := plan.WaitForApproval(ctx); err != nil {
		return nil, err
	}
	if err := recheck(ctx); err != nil {
		return nil, err
	}
	return plan.ApplyAfterApproval(ctx)
}
