package requirements

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/runner"
	"developeragent/skills"
)

type reviewerFunc func(context.Context, runner.Request) (runner.Result, error)

func (f reviewerFunc) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	return f(ctx, req)
}

func goodResult(concerns ...Concern) runner.Result {
	if concerns == nil {
		concerns = []Concern{}
	}
	b, _ := json.Marshal(Assessment{Report: "# Independent requirements review\n\n| ID | Requirement | Evidence |\n| R1 | Return the requested result | Stated |\n\nNo clarification questions needed.", Gate: "READY TO PLAN", Concerns: concerns})
	return runner.Result{Completed: true, ExitCode: 0, Output: string(b), Provider: "claude", Version: "test", Enforcement: "fake reviewer"}
}

func serviceForTest(t *testing.T, reviewer Reviewer) *Service {
	t.Helper()
	s, err := Open(t.TempDir(), reviewer)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.Close()
		_ = filepath.WalkDir(filepath.Join(s.data, "snapshots"), func(path string, entry os.DirEntry, err error) error {
			if err == nil && entry.IsDir() {
				return os.Chmod(path, 0700)
			}
			return err
		})
	})
	return s
}

func beginForTest(t *testing.T, s *Service, input BeginInput) Record {
	t.Helper()
	r, err := s.Begin(context.Background(), input)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func waitState(t *testing.T, s *Service, id, want string) Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := s.Status(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == want {
			return r
		}
		if r.Status != "running" {
			t.Fatalf("review state %s, expected %s: %s", r.Status, want, r.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("review never reached %s", want)
	return Record{}
}

func TestIndependentReviewUsesFrozenEvidenceAndSharedSkill(t *testing.T) {
	source := t.TempDir()
	if err := os.WriteFile(filepath.Join(source, "feature.txt"), []byte("original behavior"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(source, ".env"), []byte("SECRET=not-reviewable"), 0600); err != nil {
		t.Fatal(err)
	}
	requests := make(chan runner.Request, 1)
	proceed := make(chan struct{})
	s := serviceForTest(t, reviewerFunc(func(ctx context.Context, req runner.Request) (runner.Result, error) {
		requests <- req
		select {
		case <-proceed:
			return goodResult(), nil
		case <-ctx.Done():
			return runner.Result{}, ctx.Err()
		}
	}))
	r := beginForTest(t, s, BeginInput{Context: "Ticket: preserve original behavior", RepositoryPath: source})
	const codexSecret = "CODEX-PRIVATE-CONCLUSION-DO-NOT-SEND"
	if _, err := s.Review(context.Background(), ReviewInput{r.ID, codexSecret}); err != nil {
		t.Fatal(err)
	}
	var req runner.Request
	select {
	case req = <-requests:
	case <-time.After(3 * time.Second):
		t.Fatal("reviewer did not start")
	}
	canonical, _ := skills.Read("requirements-review")
	if req.Provider != "claude" || !req.ReadOnly || !strings.Contains(req.Prompt, canonical) || strings.Contains(req.Prompt, codexSecret) {
		t.Fatal("independent reviewer did not receive the exact shared skill without Codex's conclusions")
	}
	if req.Timeout != 15*time.Minute || req.OutputLimit != runner.DefaultOutputLimit || req.CWD != r.Snapshot.Path {
		t.Fatal("review was not bound to the captured snapshot and execution limits")
	}
	if contained(req.CWD, r.Artifacts.Context) || contained(req.CWD, r.Artifacts.Skill) || strings.Contains(req.Prompt, s.data) {
		t.Fatal("coordination artifacts exposed to reviewer")
	}
	if _, err := os.Stat(filepath.Join(req.CWD, ".env")); !os.IsNotExist(err) {
		t.Fatal("sensitive source file was captured")
	}
	if err := os.WriteFile(filepath.Join(source, "feature.txt"), []byte("user's later native edits"), 0600); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(req.CWD, "feature.txt"))
	if err != nil || string(b) != "original behavior" {
		t.Fatal("reviewer's evidence drifted with the original workspace")
	}
	close(proceed)
	r = waitState(t, s, r.ID, "reviewed")
	if r.SkillHash != digest(canonical) || r.ContextHash != digest(r.Context) || r.ClaudeAssessment == nil || r.Artifacts.Codex == "" {
		t.Fatal("review provenance is incomplete")
	}
	b, _ = os.ReadFile(filepath.Join(source, "feature.txt"))
	if string(b) != "user's later native edits" {
		t.Fatal("workflow modified native workspace")
	}
}

func TestDuplicateAndCrossClientCancellation(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	stopped := make(chan struct{})
	reviewer := reviewerFunc(func(ctx context.Context, req runner.Request) (runner.Result, error) {
		calls.Add(1)
		close(started)
		<-ctx.Done()
		close(stopped)
		return runner.Result{Canceled: true}, ctx.Err()
	})
	s := serviceForTest(t, reviewer)
	r := beginForTest(t, s, BeginInput{Context: "Context-only feature request"})
	input := ReviewInput{r.ID, "Initial Codex review"}
	if _, err := s.Review(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	<-started
	other, err := Open(s.data, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if repeated, err := other.Review(context.Background(), input); err != nil || repeated.Status != "running" {
		t.Fatalf("duplicate review failed: %+v %v", repeated, err)
	}
	if _, err := other.Review(context.Background(), ReviewInput{r.ID, "Different conclusions"}); err == nil {
		t.Fatal("changed an immutable initial review")
	}
	if r, err = other.Cancel(context.Background(), r.ID); err != nil || r.Status != "canceled" {
		t.Fatalf("cross-client cancellation failed: %+v %v", r, err)
	}
	select {
	case <-stopped:
	case <-time.After(3 * time.Second):
		t.Fatal("cancel did not reach the owning runner")
	}
	if _, err := other.Review(context.Background(), input); err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate delivery or cancellation launched another review")
	}
}

func TestReconcileRequiresEveryConcernAndMatchingRevision(t *testing.T) {
	c := Concern{ID: "C1", Summary: "Missing permission rule", Evidence: "Unknown: ticket omits authorization"}
	s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) { return goodResult(c), nil }))
	r := beginForTest(t, s, BeginInput{Context: "Add a user action"})
	if _, err := s.Review(context.Background(), ReviewInput{r.ID, "Codex initial review"}); err != nil {
		t.Fatal(err)
	}
	r = waitState(t, s, r.ID, "reviewed")
	in := ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, FinalAssessment: "Final matrix with permission rule", Gate: "READY TO PLAN"}
	if _, err := s.Reconcile(context.Background(), in); err == nil {
		t.Fatal("unaddressed Claude concern was accepted")
	}
	in.Decisions = []Decision{{"C1", "unresolved", "The requester must decide who may invoke this action."}}
	if _, err := s.Reconcile(context.Background(), in); err == nil {
		t.Fatal("unresolved material concern was labeled ready")
	}
	in.Gate = "HOLD"
	in.ExpectedRevision--
	if _, err := s.Reconcile(context.Background(), in); !errors.Is(err, ErrConflict) {
		t.Fatal("stale revision was accepted")
	}
	in.ExpectedRevision = r.Revision
	final, err := s.Reconcile(context.Background(), in)
	if err != nil || final.Status != "reconciled" || final.Gate != "HOLD" || final.Revision <= r.Revision {
		t.Fatalf("reconciliation failed: %+v %v", final, err)
	}
	next := beginForTest(t, s, BeginInput{Context: "Clarification: only administrators", PreviousID: r.ID})
	old, err := s.Status(context.Background(), r.ID)
	if err != nil || old.SupersededBy != next.ID || old.Status != "superseded" {
		t.Fatal("clarification did not supersede old evidence")
	}
	in.ExpectedRevision = old.Revision
	if _, err := s.Reconcile(context.Background(), in); !errors.Is(err, ErrConflict) {
		t.Fatal("superseded requirements accepted")
	}
}

func TestFailuresAreIncompleteAndNeverRetried(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result runner.Result
		err    error
	}{
		{"missing-auth", runner.Result{}, errors.New("not authenticated: api_key=supersecretvalue")},
		{"malformed", runner.Result{Completed: true, Output: "not JSON"}, nil},
		{"timeout", runner.Result{TimedOut: true}, context.DeadlineExceeded},
		{"truncated", runner.Result{Completed: true, Truncated: true, Output: goodResult().Output}, nil},
		{"false-success", runner.Result{Completed: false, Output: goodResult().Output}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) {
				calls.Add(1)
				return tc.result, tc.err
			}))
			r := beginForTest(t, s, BeginInput{Context: "Request"})
			in := ReviewInput{r.ID, "Provisional Codex report"}
			if _, err := s.Review(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			r = waitState(t, s, r.ID, "failed")
			if r.Error == "" || r.CodexAssessment == "" || r.ClaudeAssessment != nil || strings.Contains(r.Error, "supersecretvalue") {
				t.Fatalf("failure lost evidence or leaked credentials: %+v", r)
			}
			if _, err := s.Review(context.Background(), in); err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 1 {
				t.Fatal("failed review automatically retried")
			}
		})
	}
}

func TestRestartRecoversOwnerlessRunWithoutExecuting(t *testing.T) {
	var calls atomic.Int32
	reviewer := reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) {
		calls.Add(1)
		return goodResult(), nil
	})
	s := serviceForTest(t, reviewer)
	r := beginForTest(t, s, BeginInput{Context: "Request"})
	r.Status = "running"
	r.CodexAssessment = "Persisted report before a simulated process crash"
	if err := s.save(context.Background(), &r); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	other, err := Open(s.data, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	r, err = other.Status(context.Background(), r.ID)
	if err != nil || r.Status != "interrupted" || r.CodexAssessment == "" || calls.Load() != 0 {
		t.Fatalf("restart recovery failed: %+v %v", r, err)
	}
}

func TestProcessFailureIncludesBoundedRedactedDiagnostics(t *testing.T) {
	const original = "The complete private original task input"
	s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) {
		return runner.Result{
			ExitCode: 1,
			Stdout:   "private stdout payload must not be included",
			Stderr:   "Could not initialize state directory. api_key=supersecretvalue\n" + original + "\n" + strings.Repeat("details ", 1000),
		}, errors.New("process failed (exit 1): exit status 1")
	}))
	r := beginForTest(t, s, BeginInput{Context: original})
	if _, err := s.Review(context.Background(), ReviewInput{r.ID, "Initial Codex review"}); err != nil {
		t.Fatal(err)
	}
	r = waitState(t, s, r.ID, "failed")
	if !strings.Contains(r.Error, "Could not initialize state directory") || !strings.Contains(r.Error, "[REDACTED]") {
		t.Fatalf("useful redacted process diagnostic is missing: %s", r.Error)
	}
	if strings.Contains(r.Error, "supersecretvalue") || strings.Contains(r.Error, "private stdout") || strings.Contains(r.Error, original) {
		t.Fatal("process diagnostic exposed a secret or source payload")
	}
	_, stderr, found := strings.Cut(r.Error, "\nClaude stderr: ")
	if !found || len(stderr) > 2<<10 || len(r.Error) > 4<<10 || !strings.HasSuffix(stderr, " (truncated)") {
		t.Fatal("process diagnostics exceeded their bounds")
	}
}

func TestSnapshotTamperingBlocksReviewAndReconciliation(t *testing.T) {
	for _, beforeReview := range []bool{true, false} {
		t.Run(map[bool]string{true: "before-review", false: "before-reconcile"}[beforeReview], func(t *testing.T) {
			var calls atomic.Int32
			s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) {
				calls.Add(1)
				return goodResult(), nil
			}))
			source := t.TempDir()
			_ = os.WriteFile(filepath.Join(source, "code.txt"), []byte("original"), 0600)
			r := beginForTest(t, s, BeginInput{Context: "Request", RepositoryPath: source})
			if !beforeReview {
				if _, err := s.Review(context.Background(), ReviewInput{r.ID, "Initial report"}); err != nil {
					t.Fatal(err)
				}
				r = waitState(t, s, r.ID, "reviewed")
			}
			path := filepath.Join(r.Snapshot.Path, "code.txt")
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("changed evidence"), 0600); err != nil {
				t.Fatal(err)
			}
			if beforeReview {
				if _, err := s.Review(context.Background(), ReviewInput{r.ID, "Initial report"}); err != nil {
					t.Fatal(err)
				}
				waitState(t, s, r.ID, "failed")
				if calls.Load() != 0 {
					t.Fatal("tampered evidence reached Claude")
				}
			} else if _, err := s.Reconcile(context.Background(), ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, FinalAssessment: "Final report", Gate: "READY TO PLAN"}); err == nil {
				t.Fatal("tampered evidence was reconciled")
			}
		})
	}
}

func TestStorageCannotBeInsideSource(t *testing.T) {
	s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) { return goodResult(), nil }))
	if _, err := s.Begin(context.Background(), BeginInput{Context: "Request", RepositoryPath: filepath.Dir(s.data)}); err == nil {
		t.Fatal("artifact storage inside source would expose Codex's review")
	}
}

func TestConcurrentClientsClaimOnlyOnceAndShutdownInterrupts(t *testing.T) {
	var calls atomic.Int32
	started := make(chan struct{})
	reviewer := reviewerFunc(func(ctx context.Context, req runner.Request) (runner.Result, error) {
		if calls.Add(1) == 1 {
			close(started)
		}
		<-ctx.Done()
		return runner.Result{Canceled: true}, ctx.Err()
	})
	s := serviceForTest(t, reviewer)
	r := beginForTest(t, s, BeginInput{Context: "Request"})
	other, err := Open(s.data, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	var wg sync.WaitGroup
	results := make(chan error, 10)
	for i := 0; i < 10; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			client := s
			if i%2 == 1 {
				client = other
			}
			_, err := client.Review(context.Background(), ReviewInput{r.ID, "Initial report"})
			results <- err
		}(i)
	}
	wg.Wait()
	close(results)
	for err := range results {
		if err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("reviewer did not start")
	}
	if calls.Load() != 1 {
		t.Fatalf("claimed the same review %d times", calls.Load())
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := other.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := Open(s.data, reviewer)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	r, err = restarted.Status(context.Background(), r.ID)
	if err != nil || r.Status != "interrupted" || calls.Load() != 1 {
		t.Fatalf("shutdown/restart lost ownership semantics: %+v %v", r, err)
	}
}

func TestReviewWaitsForPendingClaimUntilCallerDeadline(t *testing.T) {
	s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) {
		return goodResult(), nil
	}))
	r := beginForTest(t, s, BeginInput{Context: "Request"})
	release, err := s.lock(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	defer release()

	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	_, err = s.Review(ctx, ReviewInput{r.ID, "Initial report"})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected to wait for the pending claim until the caller deadline, got %v", err)
	}
}
