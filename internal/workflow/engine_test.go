package workflow_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/demo"
	"developeragent/internal/model"
	"developeragent/internal/store"
	"developeragent/internal/workflow"
)

type agentFunc func(context.Context, workflow.AgentRequest) (workflow.AgentResult, error)

func (f agentFunc) Run(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
	return f(ctx, req)
}

func newEngine(t *testing.T) (*workflow.Engine, string, string) {
	t.Helper()
	root := t.TempDir()
	fixture, err := filepath.Abs("../../testdata/fixture-repo")
	if err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(filepath.Join(root, "data", "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	e := workflow.New(s, filepath.Join(root, "data"))
	e.Simulated, e.Agent, e.CheckRunner = true, demo.Agent{}, demo.CheckRunner
	return e, fixture, root
}

func detail(t *testing.T, e *workflow.Engine, id string) model.TaskDetail {
	t.Helper()
	d, err := e.GetTask(id)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func act(t *testing.T, e *workflow.Engine, id string, a model.Action) model.Task {
	t.Helper()
	task, err := e.Act(id, a)
	if err != nil {
		t.Fatalf("action %s: %v", a.Kind, err)
	}
	return task
}

func reach(t *testing.T, e *workflow.Engine, id string, state model.State) model.Task {
	t.Helper()
	for step := 0; step < 40; step++ {
		task := detail(t, e, id).Task
		if task.State == state {
			return task
		}
		switch task.State {
		case model.Blocked, model.Escalated, model.Canceled, model.Failed, model.Ready, model.Completed:
			t.Fatalf("wanted %s, stopped at %s: %s", state, task.State, task.Reason)
		}
		e.Tick(context.Background())
	}
	t.Fatalf("did not reach %s: %+v", state, detail(t, e, id).Task)
	return model.Task{}
}

func seed(t *testing.T, e *workflow.Engine, fixture, root string) model.Task {
	t.Helper()
	task, err := demo.Seed(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	return task
}

func approveToQueue(t *testing.T, e *workflow.Engine, task model.Task) model.Task {
	t.Helper()
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	task = reach(t, e, task.ID, model.Clarification)
	act(t, e, task.ID, model.Action{Kind: "request_changes", Text: task.Description + "\n\n" + demo.Clarification, Rationale: "TEST human clarification"})
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	task = reach(t, e, task.ID, model.AwaitingScope)
	act(t, e, task.ID, model.Action{Kind: "approve_scope", Hash: task.RequirementsHash, Decisions: map[string]string{"R1": "included", "R2": "excluded"}, Rationale: "TEST human approves shipping only"})
	task = reach(t, e, task.ID, model.AwaitingPlan)
	return act(t, e, task.ID, model.Action{Kind: "approve_plan", Hash: task.PlanHash, Rationale: "TEST exact plan approval"})
}

func TestReciprocalFixtureWorkflow(t *testing.T) {
	for _, implementer := range []string{"codex", "claude"} {
		t.Run(implementer, func(t *testing.T) {
			e, fixture, root := newEngine(t)
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			task, err := demo.Run(ctx, e, fixture, filepath.Join(root, "repositories"), implementer)
			if err != nil {
				t.Fatal(err)
			}
			d := detail(t, e, task.ID)
			if !task.Simulated || task.State != model.Ready || task.Implementer == task.Reviewer {
				t.Fatalf("incorrect role/state result: %+v", task)
			}
			if len(task.Reviews) != 2 || len(task.Fixes) != 1 || task.Reviews[0].Findings[0].Status != "open" || task.Reviews[1].Findings[0].Status != "verified" || task.Reviews[0].Findings[0].ID != task.Reviews[1].Findings[0].ID {
				t.Fatalf("review/fix history lost: %+v", task.Reviews)
			}
			for _, review := range task.Reviews {
				if review.Reviewer != task.Reviewer {
					t.Errorf("wrong reviewer direction: %s", review.Reviewer)
				}
			}
			if task.Scope.Decisions["R2"] != "excluded" || len(task.Scope.Requirements) != 1 {
				t.Fatal("explicit scope decision not retained")
			}
			seen := map[model.State]bool{}
			for _, event := range d.Events {
				seen[event.To] = true
			}
			for _, state := range []model.State{model.Clarification, model.AwaitingScope, model.Planning, model.AwaitingPlan, model.Implementing, model.Testing, model.PeerReview, model.Rework, model.Verifying, model.Ready} {
				if !seen[state] {
					t.Errorf("missing durable phase %s", state)
				}
			}
			failedEvidence, passedEvidence, rawEvidence := false, false, false
			for _, artifact := range d.Artifacts {
				if artifact.Kind == "checks" {
					var checks []model.Check
					if err := json.Unmarshal([]byte(artifact.Content), &checks); err != nil {
						t.Fatal(err)
					}
					for _, check := range checks {
						failedEvidence = failedEvidence || check.ExitCode != 0
						passedEvidence = passedEvidence || check.ExitCode == 0
					}
				}
				if artifact.Kind == "run_dual-agent-review" && strings.Contains(artifact.Content, "Deterministic fixture") {
					rawEvidence = true
				}
			}
			if !failedEvidence || !passedEvidence || !rawEvidence {
				t.Fatalf("missing audit evidence: failed=%t passed=%t raw=%t", failedEvidence, passedEvidence, rawEvidence)
			}
			for _, run := range task.Runs {
				if run.Version != "fixture-simulation/1" {
					t.Errorf("fixture presented as real provider: %+v", run)
				}
			}
			original, err := os.ReadFile(filepath.Join(d.Repository.Path, "shipping.go"))
			if err != nil || !strings.Contains(string(original), "subtotal > 100") || strings.Contains(string(original), ">= 100") {
				t.Fatalf("original checkout was changed: %s, %v", original, err)
			}
			candidate, err := os.ReadFile(filepath.Join(task.Worktree, "shipping.go"))
			if err != nil || !strings.Contains(string(candidate), "subtotal >= 100") {
				t.Fatalf("worktree fix missing: %s, %v", candidate, err)
			}
			cmd := exec.Command("git", "status", "--porcelain")
			cmd.Dir = d.Repository.Path
			if output, err := cmd.CombinedOutput(); err != nil || len(output) != 0 {
				t.Fatalf("original checkout not clean: %s, %v", output, err)
			}
			if task.Worktree == d.Repository.Path || len(task.Checks) != 1 || task.Checks[0].ExitCode != 0 || task.Verification.Criteria[0].Status != "verified" {
				t.Fatal("isolated final evidence is incomplete")
			}
			completed := act(t, e, task.ID, model.Action{Kind: "complete", Rationale: "TEST human acceptance"})
			if completed.State != model.Completed {
				t.Fatal("human completion did not persist")
			}
		})
	}
}

func TestApprovalGatesAndInvalidation(t *testing.T) {
	e, fixture, root := newEngine(t)
	var writes atomic.Int32
	e.Agent = agentFunc(func(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
		if req.Role == "implementer" || req.Role == "rework" {
			writes.Add(1)
		}
		return (demo.Agent{}).Run(ctx, req)
	})
	task := seed(t, e, fixture, root)
	for _, action := range []model.Action{{Kind: "approve_scope"}, {Kind: "approve_plan"}, {Kind: "complete"}} {
		if _, err := e.Act(task.ID, action); err == nil {
			t.Fatalf("premature %s succeeded", action.Kind)
		}
	}
	e.Tick(context.Background())
	if detail(t, e, task.ID).Task.State != model.Draft {
		t.Fatal("draft ran without explicit analyze action")
	}
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	task = reach(t, e, task.ID, model.Clarification)
	if _, err := e.Act(task.ID, model.Action{Kind: "approve_scope", Hash: task.RequirementsHash, Decisions: map[string]string{"R1": "included", "R2": "excluded"}, Rationale: "test"}); err == nil {
		t.Fatal("HOLD review was approved")
	}
	act(t, e, task.ID, model.Action{Kind: "request_changes", Text: task.Description + "\n" + demo.Clarification})
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	task = reach(t, e, task.ID, model.AwaitingScope)
	for _, action := range []model.Action{
		{Kind: "approve_scope", Hash: "stale", Decisions: map[string]string{"R1": "included", "R2": "excluded"}, Rationale: "test"},
		{Kind: "approve_scope", Hash: task.RequirementsHash, Decisions: map[string]string{"R1": "included"}},
		{Kind: "approve_scope", Hash: task.RequirementsHash, Decisions: map[string]string{"R1": "included", "R2": "excluded"}},
	} {
		if _, err := e.Act(task.ID, action); err == nil {
			t.Fatalf("invalid scope approval accepted: %+v", action)
		}
	}
	act(t, e, task.ID, model.Action{Kind: "approve_scope", Hash: task.RequirementsHash, Decisions: map[string]string{"R1": "included", "R2": "excluded"}, Rationale: "TEST human excludes proposed extras"})
	task = reach(t, e, task.ID, model.AwaitingPlan)
	if _, err := e.Act(task.ID, model.Action{Kind: "approve_plan", Hash: "old-plan"}); err == nil {
		t.Fatal("stale plan approved")
	}
	if writes.Load() != 0 || task.Worktree != "" {
		t.Fatal("implementation occurred before two valid approvals")
	}
	oldPlan := task.PlanHash
	revised := act(t, e, task.ID, model.Action{Kind: "request_changes", Text: task.Description + "\nNew acceptance detail.", Rationale: "TEST revised scope"})
	if revised.ScopeHash != "" || revised.PlanHash != "" || revised.ApprovedPlanHash != "" || revised.Requirements != nil {
		t.Fatal("specification revision retained approval authority")
	}
	if _, err := e.Act(task.ID, model.Action{Kind: "approve_plan", Hash: oldPlan}); err == nil {
		t.Fatal("old plan reused after source change")
	}
	if len(detail(t, e, task.ID).Decisions) == 0 {
		t.Fatal("invalidation erased human audit history")
	}
}

func TestReviewRoundLimit(t *testing.T) {
	e, fixture, root := newEngine(t)
	settings, _ := e.Settings()
	settings.MaxRounds = 1
	if err := e.Configure(settings); err != nil {
		t.Fatal(err)
	}
	task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err == nil || task.State != model.Escalated || len(task.Reviews) != 1 || !strings.Contains(task.Reason, "round limit") {
		t.Fatalf("round limit did not escalate: %s %s, %v", task.State, task.Reason, err)
	}
	if len(task.Fixes) != 0 {
		t.Fatal("rework ran beyond configured round cap")
	}
}

func TestMaterialDisputeEscalates(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	e.Agent = agentFunc(func(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
		result, err := (demo.Agent{}).Run(ctx, req)
		if err == nil && req.Role == "rework" {
			var response model.FixResponse
			json.Unmarshal([]byte(result.Output), &response)
			response.Responses[0].Status = "disputed"
			response.Responses[0].Response = "TEST human scope decision needed."
			b, _ := json.Marshal(response)
			result.Output = string(b)
		}
		return result, err
	})
	for i := 0; i < 10; i++ {
		e.Tick(context.Background())
		task = detail(t, e, task.ID).Task
		if task.State == model.Escalated {
			break
		}
	}
	if task.State != model.Escalated || !strings.Contains(task.Reason, "human decision") {
		t.Fatalf("dispute not surfaced: %s: %s", task.State, task.Reason)
	}
}

func TestRestartRequiresHumanRetry(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	task = reach(t, e, task.ID, model.Implementing)
	worktree := task.Worktree
	if err := e.Store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := store.Open(filepath.Join(e.DataDir, "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { reopened.Close() })
	restarted := workflow.New(reopened, e.DataDir)
	restarted.Simulated = true
	restarted.Agent, restarted.CheckRunner = demo.Agent{}, demo.CheckRunner
	if err := restarted.Recover(); err != nil {
		t.Fatal(err)
	}
	task = detail(t, restarted, task.ID).Task
	if task.State != model.Blocked || task.ResumeState != model.Implementing || task.Worktree != worktree {
		t.Fatalf("interruption reconciliation missing: %+v", task)
	}
	restarted.Tick(context.Background())
	if detail(t, restarted, task.ID).Task.State != model.Blocked {
		t.Fatal("restart silently resumed edits")
	}
	task = act(t, restarted, task.ID, model.Action{Kind: "retry", Rationale: "TEST inspected worktree before retry"})
	if task.State != model.Implementing {
		t.Fatal("explicit retry did not resume interrupted phase")
	}
}

func TestCancellationPersistsWhileAgentRuns(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Implementing)
	started := make(chan struct{})
	e.Agent = agentFunc(func(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
		if req.Role != "implementer" {
			return workflow.AgentResult{}, errors.New("unexpected test role")
		}
		close(started)
		<-ctx.Done()
		return workflow.AgentResult{ExitCode: -1}, ctx.Err()
	})
	done := make(chan struct{})
	go func() { e.Tick(context.Background()); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("agent did not start")
	}
	act(t, e, task.ID, model.Action{Kind: "cancel"})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not reach running agent")
	}
	if got := detail(t, e, task.ID).Task.State; got != model.Canceled {
		t.Fatalf("agent completion overwrote cancellation with %s", got)
	}
}

func TestMalformedTrailingOutputIsBoundedAndRetained(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := seed(t, e, fixture, root)
	var calls atomic.Int32
	e.Agent = agentFunc(func(ctx context.Context, req workflow.AgentRequest) (workflow.AgentResult, error) {
		calls.Add(1)
		result, err := (demo.Agent{}).Run(ctx, req)
		result.Output += "\nmalformed trailing bytes"
		return result, err
	})
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	e.Tick(context.Background())
	e.Tick(context.Background())
	d := detail(t, e, task.ID)
	if d.Task.State != model.Blocked || calls.Load() != 2 || len(d.Task.Runs) != 2 {
		t.Fatalf("malformed output did not stop after two attempts: state=%s calls=%d runs=%d", d.Task.State, calls.Load(), len(d.Task.Runs))
	}
	retained := false
	for _, a := range d.Artifacts {
		retained = retained || strings.Contains(a.Content, "malformed trailing bytes")
	}
	if !retained {
		t.Fatal("malformed raw output lost")
	}
}

func TestFinalAcceptanceRejectsChangedCandidate(t *testing.T) {
	e, fixture, root := newEngine(t)
	task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(task.Worktree, "shipping.go")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, []byte(strings.Replace(string(body), "subtotal >= 100", "subtotal >= 999", 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = e.Act(task.ID, model.Action{Kind: "complete", Rationale: "TEST attempt to accept stale evidence"}); err == nil {
		t.Fatal("human completion accepted a candidate changed after verification")
	}
	if got := detail(t, e, task.ID).Task.State; got == model.Completed {
		t.Fatal("changed candidate marked completed")
	}
}

func TestMovedBaseBlocksImplementation(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	d := detail(t, e, task.ID)
	path := filepath.Join(d.Repository.Path, "README.md")
	if err := os.WriteFile(path, []byte("Base branch changed after approval.\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "README.md"}, {"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null", "commit", "-m", "Move base for test"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = d.Repository.Path
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("fixture commit: %s, %v", output, err)
		}
	}
	e.Tick(context.Background())
	task = detail(t, e, task.ID).Task
	if task.State != model.Blocked || !strings.Contains(task.Reason, "base branch moved") || task.Worktree != "" {
		t.Fatalf("moved base did not block before creating worktree: %s %s", task.State, task.Reason)
	}
}

func TestLiveEngineCannotResumeSimulation(t *testing.T) {
	e, fixture, root := newEngine(t)
	task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	live := workflow.New(e.Store, e.DataDir)
	var providerCalls atomic.Int32
	live.Agent = agentFunc(func(context.Context, workflow.AgentRequest) (workflow.AgentResult, error) {
		providerCalls.Add(1)
		return workflow.AgentResult{}, errors.New("live provider should not execute a simulation")
	})
	for _, action := range []model.Action{
		{Kind: "analyze"},
		{Kind: "retry"},
		{Kind: "request_changes", Text: task.Description + "\nAttempt to restart with live providers."},
	} {
		if _, err := live.Act(task.ID, action); err == nil || !strings.Contains(err.Error(), "simulation") {
			t.Fatalf("live %s was not rejected by the simulation boundary: %v", action.Kind, err)
		}
	}
	act(t, live, task.ID, model.Action{Kind: "cancel"})
	if _, err := live.Act(task.ID, model.Action{Kind: "retry"}); err == nil || !strings.Contains(err.Error(), "simulation") {
		t.Fatalf("canceled simulation could be retried with live providers: %v", err)
	}
	// An interrupted active simulation must also be skipped by the worker, even
	// without a user action that could have rejected it first.
	pending := seed(t, e, fixture, root)
	act(t, e, pending.ID, model.Action{Kind: "analyze"})
	live.Tick(context.Background())
	if got := detail(t, live, pending.ID).Task.State; got != model.Intake || providerCalls.Load() != 0 {
		t.Fatalf("live worker advanced a simulated record: state=%s calls=%d", got, providerCalls.Load())
	}
}
