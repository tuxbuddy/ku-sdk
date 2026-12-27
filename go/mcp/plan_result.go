package mcp

import (
	"context"
	"errors"
	"time"
)

// PlanStatus is safe to serialize. The server may also return approvalToken,
// descriptions, raw diffs and replay payloads. None are retained here.
type PlanStatus struct {
	PlanID    string       `json:"planId"`
	Status    string       `json:"status"`
	LatestSeq int64        `json:"latestSeq"`
	Busy      bool         `json:"busy"`
	TimedOut  bool         `json:"timedOut"`
	Steps     []StepStatus `json:"steps"`
}

type StepStatus struct {
	StepRef
	Status   string `json:"status"`
	Approved bool   `json:"approved"`
	// A compact status read can omit this flag. Execution requires explicit false.
	DryRun *bool `json:"dryRun,omitempty"`
}

type PlanResult struct {
	PlanID  string       `json:"planId"`
	Status  string       `json:"status"`
	Applied int          `json:"applied"`
	Steps   []StepStatus `json:"steps"`
}

func validStatus(s *PlanStatus, id string) bool {
	if s.PlanID != id || s.LatestSeq < 0 {
		return false
	}
	switch s.Status {
	case "CREATED", "PENDING", "APPROVED", "APPLYING", "APPLIED", "PARTIAL_APPLIED", "FAILED", "REJECTED", "CANCELED", "EXPIRED":
	default:
		return false
	}
	seen := make(map[string]bool, len(s.Steps))
	for _, step := range s.Steps {
		if !planIDPattern.MatchString(step.StepID) || seen[step.StepID] || step.Tool == "" || step.Status == "" {
			return false
		}
		seen[step.StepID] = true
	}
	return true
}

// GetPlanStatus is a read-only lookup. It cannot authorize execution.
func (c *Client) GetPlanStatus(ctx context.Context, id string) (*PlanStatus, error) {
	if c == nil || !planIDPattern.MatchString(id) {
		return nil, ErrPlanInput
	}
	var out struct {
		PlanStatus
		TotalCount *int
	}
	if err := callPlan(ctx, c, "get_plan_approve_status", map[string]string{"planId": id}, &out); err != nil {
		return nil, err
	}
	if !validStatus(&out.PlanStatus, id) || out.TotalCount == nil || *out.TotalCount != len(out.Steps) {
		return nil, ErrPlanResponse
	}
	return &out.PlanStatus, nil
}

// AwaitPlanResult waits once. The returned cursor can be passed to the next
// call. A PENDING result may be compact when busy or timed out.
func (c *Client) AwaitPlanResult(ctx context.Context, id string, since int64, seconds int) (*PlanStatus, error) {
	if c == nil {
		return nil, ErrPlanInput
	}
	return awaitResult(ctx, c, id, since, seconds)
}

func awaitResult(ctx context.Context, c PlanCaller, id string, since int64, seconds int) (*PlanStatus, error) {
	if !planIDPattern.MatchString(id) || since < 0 || seconds < 1 || seconds > 1800 {
		return nil, ErrPlanInput
	}
	args := map[string]any{"planId": id, "timeoutSeconds": seconds, "sinceSeq": since}
	var out PlanStatus
	if err := callPlan(ctx, c, "await_plan_result", args, &out); err != nil {
		return nil, err
	}
	if !validStatus(&out, id) || out.LatestSeq < since {
		return nil, ErrPlanResponse
	}
	return &out, nil
}

func (s *planState) verify(steps []StepStatus, expected string) bool {
	if len(steps) == 0 || len(steps) != len(s.steps) {
		return false
	}
	for i, step := range steps {
		if step.StepRef != s.steps[i] || !step.Approved || step.DryRun == nil || *step.DryRun || step.Status != expected {
			return false
		}
	}
	return true
}

// WaitForApproval polls only the read-only result tool. Bound the total wait
// with a context deadline. Partial approval, terminal status or a mismatched
// receipt never enables execution. No approval token is copied to the caller.
func (p *Plan) WaitForApproval(ctx context.Context) error {
	s, err := p.lock(ctx, "PENDING")
	if err != nil {
		return err
	}
	defer s.mu.Unlock()
	for {
		status, err := awaitResult(ctx, s.client, s.id, s.cursor, 25)
		if err != nil {
			return err
		}
		s.cursor = status.LatestSeq
		switch status.Status {
		case "PENDING":
			// Back off even on a busy server returning immediately.
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(time.Second):
			}
		case "APPROVED":
			if status.Busy || status.TimedOut || !s.verify(status.Steps, "PENDING") {
				s.phase = "CLOSED"
				return ErrPlanDenied
			}
			s.phase = "APPROVED"
			return nil
		default:
			s.phase = "CLOSED"
			return ErrPlanDenied
		}
	}
}

// ApplyAfterApproval makes at most one attempt. Supply the reviewer's token
// only when the server requires explicit continuation. This never grants
// approval. ErrPlanUnconfirmed requires reconciliation by the original ID.
func (p *Plan) ApplyAfterApproval(ctx context.Context, token ...string) (*PlanResult, error) {
	if len(token) > 1 || (len(token) == 1 && token[0] == "") {
		return nil, ErrPlanInput
	}
	s, err := p.lock(ctx, "APPROVED")
	if err != nil {
		return nil, err
	}
	defer s.mu.Unlock()
	s.phase = "CLOSED"
	args := map[string]string{"planId": s.id, "taskId": s.task}
	if len(token) == 1 {
		args["approvalToken"] = token[0]
	}
	var res struct {
		PlanID, PlanStatus       string
		Success                  bool
		Applying, AlreadyApplied *bool
		Applied, Failed, Skipped *int
		Steps                    []StepStatus
	}
	if err := callPlan(ctx, s.client, "apply_plan_after_approval", args, &res); err != nil {
		return nil, errors.Join(ErrPlanUnconfirmed, err)
	}
	if res.PlanID != s.id || !res.Success || res.PlanStatus != "APPLIED" || res.Applying == nil || *res.Applying ||
		res.AlreadyApplied == nil || *res.AlreadyApplied || res.Applied == nil || *res.Applied != len(s.steps) ||
		res.Failed == nil || *res.Failed != 0 || res.Skipped == nil || *res.Skipped != 0 || !s.verify(res.Steps, "APPLIED") {
		return nil, ErrPlanUnconfirmed
	}
	return &PlanResult{PlanID: s.id, Status: res.PlanStatus, Applied: *res.Applied, Steps: res.Steps}, nil
}
