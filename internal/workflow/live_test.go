package workflow_test

import (
	"context"
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"developeragent/internal/demo"
	"developeragent/internal/model"
	"developeragent/internal/runner"
)

func TestMissingDashboardExecutableStopsBeforeOutputRetry(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := seed(t, e, fixture, root)
	e.UseLiveAdapters()
	settings, err := e.Settings()
	if err != nil {
		t.Fatal(err)
	}
	settings.CodexPath = filepath.Join(root, "missing-codex")
	if err := e.Configure(settings); err != nil {
		t.Fatal(err)
	}
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	e.Tick(context.Background())
	e.Tick(context.Background())
	task = detail(t, e, task.ID).Task
	if task.State != model.Blocked || len(task.Runs) != 1 || !strings.Contains(task.Reason, "agent did not start") || !strings.Contains(task.Reason, settings.CodexPath) {
		t.Fatalf("missing CLI should block once with its launch error: %s (%s), %d runs", task.State, task.Reason, len(task.Runs))
	}
}

// TestLiveCanonicalRequirementsIntake is deliberately opt-in: it makes one
// real read-only model request (plus at most the adapter's bounded correction)
// against a newly copied disposable fixture. It never approves implementation.
func TestLiveCanonicalRequirementsIntake(t *testing.T) {
	if os.Getenv("ENGINEER_LIVE_INTAKE") != "1" {
		t.Skip("set ENGINEER_LIVE_INTAKE=1 to run real Codex requirements intake; uses provider access")
	}
	e, fixture, root := newEngine(t)
	e.Simulated = false
	e.UseLiveAdapters()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	settings, err := e.Settings()
	if err != nil {
		t.Fatal(err)
	}
	capability, err := runner.Probe(ctx, "codex", settings.CodexPath)
	if err != nil || !capability.Supported || !capability.Authenticated {
		t.Fatalf("live intake requires supported, authenticated Codex: %v; %s; %s", err, capability.Error, capability.AuthDetail)
	}
	task, err := demo.Seed(ctx, e, fixture, filepath.Join(root, "live-intake-fixture"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	// Seed only supplies the known disposable repository and source ticket. The
	// task is live, so remove the helper's default simulated-demo display title.
	task.Title = "LIVE read-only canonical requirements intake"
	if err = e.Store.Save(&task, task.State, "test", "Live read-only fixture intake; no scope or plan approved", nil); err != nil {
		t.Fatal(err)
	}
	initial := detail(t, e, task.ID)
	before := fixtureFileHashes(t, initial.Repository.Path)
	beforeHEAD := fixtureGit(t, initial.Repository.Path, "rev-parse", "HEAD")
	if status := fixtureGit(t, initial.Repository.Path, "status", "--porcelain"); status != "" {
		t.Fatalf("new live fixture is not clean: %s", status)
	}
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	e.Tick(ctx) // Capture source and base; no provider or code edits.
	if got := detail(t, e, task.ID).Task.State; got != model.RequirementsReview {
		t.Fatalf("intake did not reach requirements review: %s", got)
	}
	e.Tick(ctx) // Real canonical skill and structured adapter; stop at human gate.
	result := detail(t, e, task.ID)
	if result.Task.State != model.AwaitingScope && result.Task.State != model.Clarification {
		t.Fatalf("live requirements intake stopped at %s: %s", result.Task.State, result.Task.Reason)
	}
	if result.Task.Simulated || result.Task.Requirements == nil || len(result.Task.Requirements.Items) == 0 || result.Task.Requirements.Outcome == "" || result.Task.Requirements.Markdown == "" || result.Task.RequirementsHash == "" {
		t.Fatal("real validated requirements report is incomplete or labeled simulated")
	}
	if result.Task.Scope != nil || result.Task.Plan != nil || result.Task.ScopeHash != "" || result.Task.ApprovedPlanHash != "" || result.Task.Worktree != "" || result.Task.Branch != "" || len(result.Decisions) != 0 || len(result.Task.Checks) != 0 {
		t.Fatal("read-only live intake granted authority or entered implementation")
	}
	if len(result.Task.Runs) == 0 {
		t.Fatal("live provider run evidence missing")
	}
	for _, run := range result.Task.Runs {
		if run.Provider != "codex" || run.Role != "requirements-review" || run.Version == "" || strings.Contains(run.Version, "fixture") || run.ExitCode != 0 {
			t.Fatalf("unexpected live run metadata: provider=%s role=%s version=%s exit=%d error=%s", run.Provider, run.Role, run.Version, run.ExitCode, run.Error)
		}
	}
	if after := fixtureFileHashes(t, result.Repository.Path); fmt.Sprint(before) != fmt.Sprint(after) {
		t.Fatal("live read-only analysis changed source repository files")
	}
	if afterHEAD := fixtureGit(t, result.Repository.Path, "rev-parse", "HEAD"); afterHEAD != beforeHEAD {
		t.Fatal("live read-only analysis changed the repository HEAD")
	}
	if status := fixtureGit(t, result.Repository.Path, "status", "--porcelain"); status != "" {
		t.Fatalf("live read-only analysis left source changes: %s", status)
	}
	if count := strings.Count(fixtureGit(t, result.Repository.Path, "worktree", "list", "--porcelain"), "worktree "); count != 1 {
		t.Fatalf("read-only intake created a Git worktree: count=%d", count)
	}
	t.Logf("Real Codex canonical requirements intake: state=%s gate=%s requirements=%d runs=%d version=%s; no approvals or code changes", result.Task.State, result.Task.Requirements.Gate, len(result.Task.Requirements.Items), len(result.Task.Runs), result.Task.Runs[len(result.Task.Runs)-1].Version)
}

func fixtureFileHashes(t *testing.T, root string) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
	for _, name := range []string{"go.mod", "shipping.go", "shipping_test.go", "TICKET.md", "README.md"} {
		body, err := os.ReadFile(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		result[name] = sha256.Sum256(body)
	}
	return result
}

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("fixture git %v: %v: %s", args, err, output)
	}
	return string(output)
}
