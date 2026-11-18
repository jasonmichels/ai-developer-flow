package workflow_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/demo"
	"developeragent/internal/model"
	"developeragent/internal/workflow"
)

func TestDecisionRationaleIsRedactedBeforePersistence(t *testing.T) {
	const secret = "known-private-gitlab-secret-for-regression"
	t.Setenv("GITLAB_TOKEN", secret)
	e, fixture, root := newEngine(t)
	task := seed(t, e, fixture, root)
	act(t, e, task.ID, model.Action{Kind: "request_changes", Text: task.Description, Rationale: "Clarification references " + secret})
	d := detail(t, e, task.ID)
	if len(d.Decisions) != 1 || !strings.Contains(d.Decisions[0].Rationale, "[REDACTED]") {
		t.Fatalf("decision did not retain a redacted rationale: %+v", d.Decisions)
	}
	serialized, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(serialized), secret) {
		t.Fatal("secret leaked into persisted task, decisions, events or artifacts")
	}
}

func TestCanceledCheckRetainsExecutionEvidence(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Testing)
	started := make(chan struct{})
	e.CheckRunner = func(ctx context.Context, _ string, _ model.Command, _ model.Settings) (model.Check, error) {
		close(started)
		<-ctx.Done()
		return model.Check{ExitCode: -1, Stdout: "check stdout before cancellation", Stderr: "check stderr before cancellation"}, ctx.Err()
	}
	done := make(chan struct{})
	go func() { e.Tick(context.Background()); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("check did not start")
	}
	act(t, e, task.ID, model.Action{Kind: "cancel"})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("check did not stop on cancellation")
	}
	d := detail(t, e, task.ID)
	if d.Task.State != model.Canceled {
		t.Fatalf("check completion replaced human cancellation with %s", d.Task.State)
	}
	retained := false
	for _, artifact := range d.Artifacts {
		if strings.Contains(artifact.Kind, "check") && strings.Contains(artifact.Content, "check stdout before cancellation") && strings.Contains(artifact.Content, "check stderr before cancellation") {
			retained = true
		}
	}
	if !retained {
		t.Fatal("canceled check's stdout/stderr were discarded before persistence")
	}
}

func TestSourceModifyingCheckRetainsExecutionEvidence(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Testing)
	e.CheckRunner = func(_ context.Context, cwd string, _ model.Command, _ model.Settings) (model.Check, error) {
		path := filepath.Join(cwd, "shipping.go")
		body, err := os.ReadFile(path)
		if err == nil {
			err = os.WriteFile(path, append(body, '\n'), 0600)
		}
		return model.Check{ExitCode: 0, Stdout: "formatter output before source mutation was detected"}, err
	}
	e.Tick(context.Background())
	d := detail(t, e, task.ID)
	if d.Task.State != model.Blocked {
		t.Fatalf("source-modifying check did not stop execution: %s", d.Task.State)
	}
	retained := false
	for _, artifact := range d.Artifacts {
		retained = retained || strings.Contains(artifact.Content, "formatter output before source mutation was detected")
	}
	if !retained {
		t.Fatal("source-modifying check output was discarded")
	}
}

func TestRenewedScopeStartsFromFreshWorktreeAndReviewHistory(t *testing.T) {
	e, fixture, root := newEngine(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	task, err := demo.Run(ctx, e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	oldWorktree := task.Worktree
	if len(task.Reviews) == 0 || oldWorktree == "" {
		t.Fatal("fixture did not reach a completed implementation")
	}
	act(t, e, task.ID, model.Action{Kind: "cancel"})
	act(t, e, task.ID, model.Action{Kind: "retry", Rationale: "Reconsider task scope after inspecting the handoff"})
	task = reach(t, e, task.ID, model.AwaitingScope)
	task = act(t, e, task.ID, model.Action{Kind: "approve_scope", Hash: task.RequirementsHash, Decisions: map[string]string{"R1": "included", "R2": "excluded"}, Rationale: "Approve a fresh scope version"})
	if task.Worktree != "" || task.Branch != "" || task.SnapshotHash != "" || len(task.Reviews) != 0 || len(task.Fixes) != 0 || len(task.Checks) != 0 || task.Verification != nil {
		t.Fatal("renewed scope retained prior execution authority or review state")
	}
	task = reach(t, e, task.ID, model.AwaitingPlan)
	act(t, e, task.ID, model.Action{Kind: "approve_plan", Hash: task.PlanHash, Rationale: "Approve the new exact plan"})
	task = reach(t, e, task.ID, model.Implementing)
	if task.Worktree == oldWorktree || task.Worktree == "" {
		t.Fatal("renewed plan reused an earlier scope's worktree")
	}
	if _, err := os.Stat(oldWorktree); err != nil {
		t.Fatalf("prior worktree was not preserved for human inspection: %v", err)
	}
	oldSource, err := os.ReadFile(filepath.Join(oldWorktree, "shipping.go"))
	if err != nil || !strings.Contains(string(oldSource), "subtotal >= 100") {
		t.Fatalf("previous implementation was changed or lost: %v", err)
	}
	newSource, err := os.ReadFile(filepath.Join(task.Worktree, "shipping.go"))
	if err != nil || !strings.Contains(string(newSource), "subtotal > 100") {
		t.Fatalf("new worktree does not start from the approved base: %v", err)
	}
	retained := false
	for _, artifact := range detail(t, e, task.ID).Artifacts {
		retained = retained || artifact.Kind == "review"
	}
	if !retained {
		t.Fatal("fresh execution discarded earlier immutable review artifacts")
	}
}

func TestActiveMetadataActionCannotRepeatWriter(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Implementing)
	started, finish := make(chan struct{}), make(chan struct{})
	var writes atomic.Int32
	e.Agent = agentFunc(func(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
		if req.Role == "implementer" {
			writes.Add(1)
			close(started)
			select {
			case <-finish:
			case <-ctx.Done():
				return workflow.AgentResult{}, ctx.Err()
			}
		}
		return (demo.Agent{}).Run(ctx, req)
	})
	done := make(chan struct{})
	go func() { e.Tick(context.Background()); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not start")
	}
	_, actionErr := e.Act(task.ID, model.Action{Kind: "draft_questions"})
	close(finish)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not finish")
	}
	if actionErr == nil {
		t.Fatal("metadata action superseded a live writer's execution revision")
	}
	if state := detail(t, e, task.ID).Task.State; state != model.Testing {
		t.Fatalf("writer did not advance to checks: %s", state)
	}
	e.Tick(context.Background())
	if writes.Load() != 1 {
		t.Fatalf("writer automatically repeated %d times", writes.Load())
	}
}

func TestEmptyIndependentReviewIsNotSuccess(t *testing.T) {
	for _, empty := range []string{"{}", "null"} {
		t.Run(empty, func(t *testing.T) {
			e, fixture, root := newEngine(t)
			task := approveToQueue(t, e, seed(t, e, fixture, root))
			reach(t, e, task.ID, model.PeerReview)
			var reviews atomic.Int32
			e.Agent = agentFunc(func(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
				if req.Role == "dual-agent-review" {
					reviews.Add(1)
					return workflow.AgentResult{Output: empty, ExitCode: 0, Version: "empty-review-fixture"}, nil
				}
				return (demo.Agent{}).Run(ctx, req)
			})
			e.Tick(context.Background())
			d := detail(t, e, task.ID)
			if d.Task.State != model.Blocked || reviews.Load() != 2 || len(d.Task.Reviews) != 0 {
				t.Fatalf("empty review accepted: state=%s attempts=%d reviews=%d", d.Task.State, reviews.Load(), len(d.Task.Reviews))
			}
		})
	}
}
