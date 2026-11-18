package workflow_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"developeragent/internal/model"
	"developeragent/internal/runner"
	"developeragent/internal/workflow"
)

// This opt-in integration test authorizes one hardcoded change in a disposable
// fixture. It invokes the production adapters directly; it does not approve
// scope/plan artifacts, manufacture human decisions, or run a production task.
func TestLiveStagingPublication(t *testing.T) {
	if os.Getenv("ENGINEER_LIVE_STAGING") != "1" {
		t.Skip("set ENGINEER_LIVE_STAGING=1 for an authenticated Codex staging/publication fixture")
	}
	e, fixture, root := newEngine(t)
	e.Simulated = false
	task := seed(t, e, fixture, root)
	repo := detail(t, e, task.ID).Repository
	e.UseLiveAdapters()
	ctx, cancel := context.WithTimeout(context.Background(), 150*time.Second)
	defer cancel()
	settings, err := e.Settings()
	if err != nil {
		t.Fatal(err)
	}
	capability, err := runner.Probe(ctx, "codex", settings.CodexPath)
	if err != nil || !capability.Supported || !capability.Authenticated {
		t.Fatalf("live fixture needs authenticated Codex: %v; %s; %s", err, capability.Error, capability.AuthDetail)
	}
	before, err := os.ReadFile(filepath.Join(repo.Path, "shipping.go"))
	if err != nil || strings.Count(string(before), "subtotal > 100") != 1 {
		t.Fatalf("fixture must begin with the deliberate threshold defect: %v", err)
	}
	head := fixtureGit(t, repo.Path, "rev-parse", "HEAD")
	beforeSource := liveTreeHashes(t, repo.Path, true)
	beforeGit := liveTreeHashes(t, filepath.Join(repo.Path, ".git"), false)
	command := model.Command{Name: "shipping fixture tests", Argv: []string{"go", "test", "./..."}}
	failed, err := e.CheckRunner(ctx, repo.Path, command, settings)
	if err == nil || failed.ExitCode == 0 || !strings.Contains(failed.Stdout, "ShippingCost(100) = 10; want 0") {
		t.Fatalf("production staged check did not observe the seeded bug: %v\n%s\n%s", err, failed.Stdout, failed.Stderr)
	}
	result, err := e.Agent.Run(ctx, workflow.AgentRequest{
		Provider: "codex", Role: "implementer", CWD: repo.Path, Settings: settings,
		Prompt: "This is a preauthorized disposable integration-test fixture. In shipping.go, replace the single expression `subtotal > 100` with `subtotal >= 100`. Make no other changes to any file, permissions, Git metadata, or runtime configuration. Do not run tests or install dependencies; the host will run the existing tests separately. Return only a JSON object with exactly one nonempty string field: {\"summary\":\"...\"}.",
	})
	if err != nil || !result.Completed {
		t.Fatalf("live staged implementation/publication failed: %v; completed=%t exit=%d\n%s\n%s", err, result.Completed, result.ExitCode, result.Stdout, result.Stderr)
	}
	if result.Version == "" || strings.Contains(result.Version, "fixture") {
		t.Fatalf("expected real provider evidence, got %q", result.Version)
	}
	var response struct {
		Summary string `json:"summary"`
	}
	if err = json.Unmarshal([]byte(result.Output), &response); err != nil || response.Summary == "" {
		t.Fatalf("real provider summary is invalid: %v %s", err, result.Output)
	}
	after, err := os.ReadFile(filepath.Join(repo.Path, "shipping.go"))
	expected := strings.Replace(string(before), "subtotal > 100", "subtotal >= 100", 1)
	if err != nil || string(after) != expected {
		t.Fatalf("published candidate differs from the one authorized replacement: %v\n%s", err, after)
	}
	afterSource := liveTreeHashes(t, repo.Path, true)
	beforeSource["shipping.go"] = sha256.Sum256([]byte(expected))
	if !reflect.DeepEqual(beforeSource, afterSource) {
		t.Fatal("publication changed or added another source/runtime file")
	}
	if !reflect.DeepEqual(beforeGit, liveTreeHashes(t, filepath.Join(repo.Path, ".git"), false)) {
		t.Fatal("live implementation changed Git metadata")
	}
	passed, err := e.CheckRunner(ctx, repo.Path, command, settings)
	if err != nil || passed.ExitCode != 0 || !strings.Contains(passed.Stdout, "ok  ") {
		t.Fatalf("production staged verification did not pass: %v\n%s\n%s", err, passed.Stdout, passed.Stderr)
	}
	if !reflect.DeepEqual(afterSource, liveTreeHashes(t, repo.Path, true)) || !reflect.DeepEqual(beforeGit, liveTreeHashes(t, filepath.Join(repo.Path, ".git"), false)) {
		t.Fatal("production verification changed canonical source or Git metadata")
	}
	if fixtureGit(t, repo.Path, "rev-parse", "HEAD") != head {
		t.Fatal("fixture HEAD changed")
	}
	if changed := strings.TrimSpace(fixtureGit(t, repo.Path, "diff", "--name-only", "HEAD")); changed != "shipping.go" {
		t.Fatalf("unexpected published delta: %q", changed)
	}
	state := detail(t, e, task.ID)
	if len(state.Decisions) != 0 || state.Task.Scope != nil || state.Task.Plan != nil {
		t.Fatal("adapter fixture fabricated workflow approvals")
	}
	t.Logf("Real %s completed=%t process_exit=%d: seeded Go check failed, one-file stage published, staged Go check passed, HEAD/Git metadata/runtime files unchanged; no workflow approvals", result.Version, result.Completed, result.ExitCode)
}

func liveTreeHashes(t *testing.T, root string, excludeGit bool) map[string][32]byte {
	t.Helper()
	result := map[string][32]byte{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if excludeGit && entry.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !entry.Type().IsRegular() {
			t.Fatalf("fixture contains non-regular path %s", path)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		name, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		result[filepath.ToSlash(name)] = sha256.Sum256(data)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return result
}
