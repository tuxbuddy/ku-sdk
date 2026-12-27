package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"
)

var (
	ErrPlanInput       = errors.New("mcp: invalid change plan input")
	ErrPlanState       = errors.New("mcp: operation not allowed in current plan state")
	ErrPlanResponse    = errors.New("mcp: inconsistent change plan receipt")
	ErrPlanDenied      = errors.New("mcp: change plan was not fully approved")
	ErrPlanPreflight   = errors.New("mcp: step did not pass dry-run")
	ErrPlanCall        = errors.New("mcp: change plan call failed")
	ErrPlanUnconfirmed = errors.New("mcp: change execution unconfirmed, check the original plan before taking further action")
	planIDPattern      = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,127}$`)
	taskIDPattern      = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

// PlanCaller is the tool transport used by a change worker. Implementations
// must not retry writes. Client implements this interface. RPC Reader and the
// REST approval client have no role in the worker's plan state machine.
type PlanCaller interface {
	CallToolJSON(context.Context, string, any, any) error
}

type PlanDraft struct {
	TaskID      string `json:"taskId"`
	TaskTitle   string `json:"taskTitle,omitempty"`
	Description string `json:"description"`
}

type PlanStep struct {
	Tool        string         `json:"tool"`
	Description string         `json:"description"`
	Args        map[string]any `json:"args"`
}

type StepRef struct {
	StepID string `json:"stepId"`
	Tool   string `json:"tool"`
}

// Plan tracks the exact steps submitted by this worker. Copies share the
// same guard. A failed or ambiguous mutation closes this handle for writes.
// Use Client.GetPlanStatus with ID() for reconciliation, never resend blindly.
type Plan struct{ state *planState }
type planState struct {
	mu              sync.Mutex
	client          PlanCaller
	id, task, phase string
	steps           []StepRef
	cursor          int64
}

func (p *Plan) ID() string {
	if p == nil || p.state == nil {
		return ""
	}
	return p.state.id
}

// CreatePlan starts an empty task-bound draft. No step is applied or approved.
func (c *Client) CreatePlan(ctx context.Context, draft PlanDraft) (*Plan, error) {
	if c == nil {
		return nil, ErrPlanInput
	}
	return CreatePlan(ctx, c, draft)
}

// CreatePlan accepts a caller for services that already wrap CallToolJSON.
func CreatePlan(ctx context.Context, c PlanCaller, draft PlanDraft) (*Plan, error) {
	if c == nil || !taskIDPattern.MatchString(draft.TaskID) || strings.TrimSpace(draft.Description) == "" || utf8.RuneCountInString(draft.TaskTitle) > 256 {
		return nil, ErrPlanInput
	}
	var res struct {
		PlanID, TaskID, Status string
		StepCount              *int
	}
	if err := callPlan(ctx, c, "create_plan", draft, &res); err != nil {
		return nil, err
	}
	if !planIDPattern.MatchString(res.PlanID) || res.TaskID != draft.TaskID || res.Status != "CREATED" || res.StepCount == nil || *res.StepCount != 0 {
		return nil, ErrPlanResponse
	}
	return &Plan{state: &planState{client: c, id: res.PlanID, task: draft.TaskID, phase: "CREATED"}}, nil
}

// Never propagate tool bodies, dry-run output, approval tokens or transport
// diagnostics to job logs. Preserve cancellation for clients waiting on reads.
func callPlan(ctx context.Context, c PlanCaller, tool string, args, out any) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	err := c.CallToolJSON(ctx, tool, args, out)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case err == nil:
		return nil
	case errors.Is(err, context.Canceled):
		return context.Canceled
	case errors.Is(err, context.DeadlineExceeded):
		return context.DeadlineExceeded
	default:
		return ErrPlanCall
	}
}

func (p *Plan) lock(ctx context.Context, phase string) (*planState, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if p == nil || p.state == nil || !p.state.mu.TryLock() {
		return nil, ErrPlanState
	}
	if p.state.phase != phase {
		p.state.mu.Unlock()
		return nil, ErrPlanState
	}
	return p.state, nil
}

func validStep(step PlanStep) bool {
	if strings.TrimSpace(step.Description) == "" || len(step.Args) == 0 {
		return false
	}
	switch step.Tool {
	case "apply_k8s", "patch_k8s", "delete_k8s", "delete_k8s_collection", "drain_node", "evict_pod", "scale_workload", "rollback_workload", "restart_workload", "exec_pod_change":
	default:
		return false
	}
	if v, has := step.Args["dryRun"]; has && v != false {
		return false
	}
	_, err := json.Marshal(step.Args)
	return err == nil
}

// AppendStep requires an accepted preflight with a supported dry-run. The
// approval and execution receipts must refer to these exact step IDs.
func (p *Plan) AppendStep(ctx context.Context, step PlanStep) (StepRef, error) {
	if !validStep(step) {
		return StepRef{}, ErrPlanInput
	}
	s, err := p.lock(ctx, "CREATED")
	if err != nil {
		return StepRef{}, err
	}
	defer s.mu.Unlock()
	s.phase = "CLOSED"
	var res struct {
		PlanID, StepID, Status      string
		Accepted, DryRunUnsupported *bool
		StepCount                   *int
		DryRunStatusCode            int
	}
	args := struct {
		PlanID string `json:"planId"`
		PlanStep
	}{s.id, step}
	if err := callPlan(ctx, s.client, "append_step_to_plan", args, &res); err != nil {
		return StepRef{}, err
	}
	if res.Accepted == nil {
		return StepRef{}, ErrPlanResponse
	}
	if !*res.Accepted || res.DryRunUnsupported == nil || *res.DryRunUnsupported || res.DryRunStatusCode != 200 {
		return StepRef{}, ErrPlanPreflight
	}
	if res.PlanID != s.id || !planIDPattern.MatchString(res.StepID) || res.Status != "PENDING" || res.StepCount == nil || *res.StepCount != len(s.steps)+1 {
		return StepRef{}, ErrPlanResponse
	}
	for _, seen := range s.steps {
		if seen.StepID == res.StepID {
			return StepRef{}, ErrPlanResponse
		}
	}
	ref := StepRef{StepID: res.StepID, Tool: step.Tool}
	s.steps = append(s.steps, ref)
	s.phase = "CREATED"
	return ref, nil
}

// Finalize submits the draft for external review and freezes the step list.
func (p *Plan) Finalize(ctx context.Context) error {
	s, err := p.lock(ctx, "CREATED")
	if err != nil {
		return err
	}
	defer s.mu.Unlock()
	if len(s.steps) == 0 {
		return ErrPlanState
	}
	s.phase = "CLOSED"
	var res struct {
		PlanID, Status string
		StepCount      *int
	}
	if err := callPlan(ctx, s.client, "finalize_plan", map[string]string{"planId": s.id}, &res); err != nil {
		return err
	}
	if res.PlanID != s.id || res.Status != "PENDING" || res.StepCount == nil || *res.StepCount != len(s.steps) {
		return ErrPlanResponse
	}
	s.phase = "PENDING"
	return nil
}
