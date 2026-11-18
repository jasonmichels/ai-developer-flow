package workflow_test

import (
	"context"
	"errors"
	"io/fs"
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

func nativeAction(t *testing.T, e *workflow.Engine, id, kind, note string) model.Task {
	t.Helper()
	task := detail(t, e, id).Task
	a := model.Action{Kind: kind, Rationale: note}
	if task.Native != nil {
		a.Hash = task.Native.ID
	}
	return act(t, e, id, a)
}

func fakeNative(e *workflow.Engine) *atomic.Int32 {
	var calls atomic.Int32
	e.NativePrepare = func(_ context.Context, provider, cwd, path, prompt, title string) (model.NativeSession, error) {
		calls.Add(1)
		return model.NativeSession{SessionID: "native-test-session", OpenURL: "codex://threads/native-test-session", StartCommand: "native start", ResumeCommand: "native resume"}, nil
	}
	e.NativeUpdate = func(context.Context, string, string, string) error { return nil }
	return &calls
}

func TestNativeFirstWaitsForApprovedWorktreeAndExplicitPreparation(t *testing.T) {
	e, fixture, root := newEngine(t)
	seeded := seed(t, e, fixture, root)
	task, err := e.CreateTask(model.NewTask{Title: seeded.Title, Description: seeded.Description, RepositoryID: seeded.RepositoryID, Implementer: "codex", NativeFirst: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = e.Act(task.ID, model.Action{Kind: "native_takeover"}); err == nil {
		t.Fatal("native implementation started before approval")
	}
	var writers atomic.Int32
	e.Agent = agentFunc(func(ctx context.Context, q workflow.AgentRequest) (workflow.AgentResult, error) {
		if q.Role == "implementer" || q.Role == "rework" {
			writers.Add(1)
		}
		return (demo.Agent{}).Run(ctx, q)
	})
	prepares := fakeNative(e)
	approveToQueue(t, e, task)
	task = reach(t, e, task.ID, model.NativeControl)
	if task.Native == nil || task.Native.Provider != "codex" || task.Worktree == "" || task.Native.BaselineHash == "" || writers.Load() != 0 || prepares.Load() != 0 {
		t.Fatalf("native-first handoff invoked a provider or lost context: %+v, writers=%d, prepares=%d", task.Native, writers.Load(), prepares.Load())
	}
	contextBytes, err := os.ReadFile(task.Native.ContextPath)
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasPrefix(task.Native.ContextPath, task.Worktree+string(filepath.Separator)) || !strings.Contains(string(contextBytes), task.ScopeHash) || !strings.Contains(string(contextBytes), "-action return") || !strings.Contains(string(contextBytes), "Approved implementation plan") {
		t.Fatalf("native context missing boundaries or stored in source: %s", task.Native.ContextPath)
	}
	if info, err := os.Stat(task.Native.ContextPath); err != nil || info.Mode().Perm()&0077 != 0 {
		t.Fatal("native context is not private")
	}
	task = nativeAction(t, e, task.ID, "native_prepare", "")
	nativeAction(t, e, task.ID, "native_prepare", "")
	if task.Native.SessionID == "" || prepares.Load() != 1 {
		t.Fatal("native prepare did not persist and reuse its session")
	}
	for _, kind := range []string{"cancel", "retry", "request_changes", "complete", "native_takeover"} {
		if _, err = e.Act(task.ID, model.Action{Kind: kind, Text: task.Description}); err == nil {
			t.Fatalf("%s escaped native ownership", kind)
		}
	}
	e.Tick(context.Background())
	if writers.Load() != 0 || detail(t, e, task.ID).Task.State != model.NativeControl {
		t.Fatal("worker ran while native control was held")
	}
}

func TestNativeTakeoverWaitsForCanceledWorkerFinalRecord(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Implementing)
	started, stopped, cleanup := make(chan struct{}), make(chan struct{}), make(chan struct{})
	e.Agent = agentFunc(func(ctx context.Context, _ workflow.AgentRequest) (workflow.AgentResult, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		<-cleanup
		return workflow.AgentResult{ExitCode: -1, Stdout: "native takeover retained worker output"}, ctx.Err()
	})
	done := make(chan struct{})
	go func() { e.Tick(context.Background()); close(done) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("writer did not start")
	}
	if _, err := e.Act(task.ID, model.Action{Kind: "native_takeover", Provider: "claude"}); err == nil {
		t.Fatal("independent reviewer was allowed to become the native implementer")
	}
	task = act(t, e, task.ID, model.Action{Kind: "native_takeover", Provider: "codex"})
	if task.State != model.Pausing || task.Native == nil {
		t.Fatal("live worker did not enter durable pausing")
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("takeover did not cancel the worker")
	}
	for _, kind := range []string{"native_prepare", "native_return", "cancel"} {
		if _, err := e.Act(task.ID, model.Action{Kind: kind, Hash: task.Native.ID, Rationale: "All native sessions stopped"}); err == nil {
			t.Fatalf("%s succeeded before worker cleanup", kind)
		}
	}
	close(cleanup)
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("takeover did not complete after worker cleanup")
	}
	d := detail(t, e, task.ID)
	if d.Task.State != model.NativeControl || d.Task.Native.Provider != "codex" || d.Task.Native.ContextPath == "" {
		t.Fatalf("worker overwrote native ownership: %+v", d.Task)
	}
	retained := false
	for _, artifact := range d.Artifacts {
		retained = retained || strings.Contains(artifact.Content, "native takeover retained worker output")
	}
	if !retained {
		t.Fatal("canceled worker evidence lost")
	}
}

func TestNativeReturnRevalidatesCandidateAndRenewsIndependentProof(t *testing.T) {
	e, fixture, root := newEngine(t)
	task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	oldSnapshot, reviewCount, fixCount := task.SnapshotHash, len(task.Reviews), len(task.Fixes)
	fakeNative(e)
	task = act(t, e, task.ID, model.Action{Kind: "native_takeover"})
	task = nativeAction(t, e, task.ID, "native_prepare", "")
	for _, a := range []model.Action{
		{Kind: "native_return", Hash: task.Native.ID},
		{Kind: "native_return", Hash: "stale-handoff", Rationale: "All native sessions stopped"},
	} {
		if _, err = e.Act(task.ID, a); err == nil {
			t.Fatal("native return accepted missing attestation or stale handoff")
		}
	}
	path := filepath.Join(task.Worktree, "shipping.go")
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, append(body, []byte("\n// Human clarified the shipping boundary implementation.\n")...), 0600); err != nil {
		t.Fatal(err)
	}
	const returnNote = "All native sessions are closed; clarified the shipping implementation comment"
	task = nativeAction(t, e, task.ID, "native_return", returnNote)
	if task.State != model.Testing || task.Native.ReturnedAt.IsZero() || task.Verification != nil || len(task.Checks) != 0 || task.MRDraft != "" || len(task.Reviews) != reviewCount || len(task.Fixes) != fixCount || task.SnapshotHash == oldSnapshot {
		t.Fatalf("return failed to invalidate current evidence or retain history: %+v", task)
	}
	if _, err = e.Act(task.ID, model.Action{Kind: "complete"}); err == nil {
		t.Fatal("old native proof allowed completion")
	}
	gotReviewNote := false
	e.Agent = agentFunc(func(ctx context.Context, q workflow.AgentRequest) (workflow.AgentResult, error) {
		if q.Role == "dual-agent-review" {
			gotReviewNote = strings.Contains(q.Prompt, returnNote) && strings.Contains(q.Prompt, "native_implementation_note")
			if strings.Contains(q.Prompt, task.Native.ContextPath) || strings.Contains(q.Prompt, task.Native.SessionID) {
				t.Fatal("native session metadata leaked into independent review context")
			}
		}
		return (demo.Agent{}).Run(ctx, q)
	})
	task = reach(t, e, task.ID, model.Ready)
	if !gotReviewNote || task.Native.ReturnNote != returnNote {
		t.Fatal("human native return note did not reach the independent reviewer")
	}
	if len(task.Reviews) != reviewCount+1 || task.Reviews[len(task.Reviews)-1].SnapshotHash != task.SnapshotHash || task.Verification.SnapshotHash != task.SnapshotHash {
		t.Fatal("native return did not get fresh snapshot-bound independent review")
	}
	session, snapshot, checks := task.Native.SessionID, task.SnapshotHash, len(task.Checks)
	updates := 0
	e.NativeUpdate = func(_ context.Context, provider, sessionID, prompt string) error {
		updates++
		if provider != "codex" || sessionID != session || !strings.Contains(prompt, "refreshed final") {
			t.Fatal("final handoff did not update the same native conversation")
		}
		return nil
	}
	task = nativeAction(t, e, task.ID, "native_finish", "Native conversation is idle; show me the final review")
	if task.State != model.Ready || task.Native.SessionID != session || task.SnapshotHash != snapshot || len(task.Checks) != checks || task.Native.FinalPreparedAt.IsZero() || updates != 1 {
		t.Fatal("finishing in native app changed ownership or final proof")
	}
	e.NativeUpdate = func(context.Context, string, string, string) error { return errors.New("native conversation busy") }
	if _, err = e.Act(task.ID, model.Action{Kind: "native_finish", Hash: task.Native.ID, Rationale: "Native conversation is idle"}); err == nil {
		t.Fatal("failed native context sync was reported successful")
	}
	task = detail(t, e, task.ID).Task
	if task.State != model.Ready || task.Verification == nil || task.SnapshotHash != snapshot || !task.Native.FinalPreparedAt.IsZero() {
		t.Fatal("failed native context sync lost proof or kept stale success marker")
	}
}

func TestNativeOwnershipSurvivesRestartAndRejectsReplacedWorktree(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Implementing)
	task = act(t, e, task.ID, model.Action{Kind: "native_takeover"})
	// Simulate process death after recording pause intent, before exporting.
	from := task.State
	task.State = model.Pausing
	if err := e.Store.Save(&task, from, "test", "interrupted native handoff", nil); err != nil {
		t.Fatal(err)
	}
	restarted := workflow.New(e.Store, e.DataDir)
	restarted.Simulated = true
	var calls atomic.Int32
	restarted.Agent = agentFunc(func(context.Context, workflow.AgentRequest) (workflow.AgentResult, error) {
		calls.Add(1)
		return workflow.AgentResult{}, errors.New("must not run")
	})
	if err := restarted.Recover(); err != nil {
		t.Fatal(err)
	}
	restarted.Tick(context.Background())
	task = detail(t, restarted, task.ID).Task
	if task.State != model.NativeControl || calls.Load() != 0 {
		t.Fatal("restart resumed an automated writer instead of retaining native ownership")
	}
	original := task.Worktree + "-original"
	if err := os.Rename(task.Worktree, original); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(task.Worktree, 0700); err != nil {
		t.Fatal(err)
	}
	gitFile, err := os.ReadFile(filepath.Join(original, ".git"))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(task.Worktree, ".git"), gitFile, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = restarted.Act(task.ID, model.Action{Kind: "native_return", Hash: task.Native.ID, Rationale: "All native sessions are closed"}); err == nil {
		t.Fatal("native return accepted a substituted worktree root")
	}
}

func TestNativeReturnReleasesBlockedOwnershipWithoutRepeatingWriter(t *testing.T) {
	for _, cause := range []string{"out-of-plan", "stale-approval"} {
		t.Run(cause, func(t *testing.T) {
			e, fixture, root := newEngine(t)
			task := approveToQueue(t, e, seed(t, e, fixture, root))
			reach(t, e, task.ID, model.Implementing)
			task = act(t, e, task.ID, model.Action{Kind: "native_takeover"})
			if cause == "out-of-plan" {
				if err := os.WriteFile(filepath.Join(task.Worktree, "unapproved.txt"), []byte("retain this human work"), 0600); err != nil {
					t.Fatal(err)
				}
			} else {
				task.ApprovedPlanHash = "stale-plan"
				if err := e.Store.Save(&task, task.State, "test", "simulate stale approval", nil); err != nil {
					t.Fatal(err)
				}
			}
			task = nativeAction(t, e, task.ID, "native_return", "All native sessions are closed; bring changes back for review")
			if task.State != model.Blocked || task.ResumeState != model.Intake || task.Native.ReturnedAt.IsZero() || len(task.Checks) != 0 || task.Verification != nil {
				t.Fatalf("invalid native candidate did not release ownership into safe intake: %+v", task)
			}
			e.Tick(context.Background())
			if got := detail(t, e, task.ID).Task.State; got != model.Blocked {
				t.Fatalf("blocked native return resumed automatically: %s", got)
			}
			task = act(t, e, task.ID, model.Action{Kind: "retry", Rationale: "Review the changed scope"})
			if task.State != model.Intake {
				t.Fatal("retry repeated a writer instead of renewing intake")
			}
		})
	}
}

func TestInterruptedNativePreparationFailureDoesNotTrapPausing(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := approveToQueue(t, e, seed(t, e, fixture, root))
	reach(t, e, task.ID, model.Implementing)
	task = act(t, e, task.ID, model.Action{Kind: "native_takeover"})
	from := task.State
	task.State = model.Pausing
	if err := e.Store.Save(&task, from, "test", "interrupted native preparation", nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(task.Worktree, task.Worktree+"-retained"); err != nil {
		t.Fatal(err)
	}
	restarted := workflow.New(e.Store, e.DataDir)
	restarted.Simulated = true
	if err := restarted.Recover(); err != nil {
		t.Fatal(err)
	}
	task = detail(t, restarted, task.ID).Task
	if task.State != model.Blocked || task.ResumeState != model.Intake || !strings.Contains(task.Reason, "native control was not granted") {
		t.Fatalf("preparation failure trapped native ownership: %+v", task)
	}
}

func TestNativeFinalContextRevalidatesAfterMetadataOperation(t *testing.T) {
	for _, timing := range []string{"during-prepare", "before-refresh", "during-update"} {
		t.Run(timing, func(t *testing.T) {
			e, fixture, root := newEngine(t)
			task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
			if err != nil {
				t.Fatal(err)
			}
			fakeNative(e)
			mutate := func() {
				path := filepath.Join(task.Worktree, "shipping.go")
				body, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(path, append(body, []byte("\n// Unexpected source mutation during metadata synchronization.\n")...), 0600); err != nil {
					t.Fatal(err)
				}
			}
			if timing == "during-prepare" {
				e.NativePrepare = func(context.Context, string, string, string, string, string) (model.NativeSession, error) {
					mutate()
					return model.NativeSession{SessionID: "created-session"}, nil
				}
			} else {
				task = nativeAction(t, e, task.ID, "native_finish", "Native conversation is idle")
				if task.Native.FinalPreparedAt.IsZero() {
					t.Fatal("initial final handoff was not prepared")
				}
				if timing == "before-refresh" {
					mutate()
				} else {
					e.NativeUpdate = func(context.Context, string, string, string) error { mutate(); return nil }
				}
			}
			a := model.Action{Kind: "native_finish", Rationale: "Native conversation is idle"}
			if task.Native != nil {
				a.Hash = task.Native.ID
			}
			if _, err = e.Act(task.ID, a); err == nil {
				t.Fatal("changed candidate was reported as a current native final handoff")
			}
			task = detail(t, e, task.ID).Task
			if task.State != model.Blocked || task.ResumeState != model.Testing || task.Verification != nil || len(task.Checks) != 0 || task.MRDraft != "" || task.Native == nil || !task.Native.FinalPreparedAt.IsZero() {
				t.Fatalf("changed candidate retained current final proof: %+v", task)
			}
		})
	}
}

func TestNativeFinishRejectsLegacyUnboundProofBeforeOpeningProvider(t *testing.T) {
	e, fixture, root := newEngine(t)
	task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	task.Reviews[len(task.Reviews)-1].SnapshotHash = ""
	if err = e.Store.Save(&task, task.State, "test", "legacy review without candidate binding", nil); err != nil {
		t.Fatal(err)
	}
	calls := fakeNative(e)
	if _, err = e.Act(task.ID, model.Action{Kind: "native_finish", Rationale: "Native conversation is idle"}); err == nil {
		t.Fatal("legacy unbound review was labeled a verified native final handoff")
	}
	if calls.Load() != 0 || detail(t, e, task.ID).Task.Native != nil {
		t.Fatal("provider opened before final evidence was validated")
	}
}

func TestFinalAcceptanceRejectsIdenticalReplacementOfNativeWorktree(t *testing.T) {
	e, fixture, root := newEngine(t)
	task, err := demo.Run(context.Background(), e, fixture, filepath.Join(root, "repositories"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	fakeNative(e)
	task = nativeAction(t, e, task.ID, "native_finish", "Native conversation is idle")
	original := task.Worktree + "-original"
	if err = os.Rename(task.Worktree, original); err != nil {
		t.Fatal(err)
	}
	if err = filepath.WalkDir(original, func(path string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		rel, err := filepath.Rel(original, path)
		if err != nil {
			return err
		}
		target := filepath.Join(task.Worktree, rel)
		info, err := entry.Info()
		if err != nil {
			return err
		}
		if entry.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	}); err != nil {
		t.Fatal(err)
	}
	snapshot, err := e.Workspaces.Snapshot(context.Background(), task.Worktree, task.BaseSHA)
	if err != nil {
		t.Fatal(err)
	}
	defer e.Workspaces.RemoveSnapshot(snapshot.Path)
	if snapshot.Hash != task.SnapshotHash {
		t.Fatal("test replacement did not preserve the exact reviewed bytes")
	}
	if _, err = e.Act(task.ID, model.Action{Kind: "complete", Rationale: "Attempt to accept replaced native worktree"}); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Fatalf("native final acceptance did not check worktree identity: %v", err)
	}
	if detail(t, e, task.ID).Task.State != model.Ready {
		t.Fatal("substituted worktree was accepted")
	}
}
