package requirements

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
)

// Claude can finish and reconcile while Neon is still working. Both receive
// the formal evidence location but retain an ordinary project session.
func TestPairedRequirementsAdvisoryDoesNotHoldClaude(t *testing.T) {
	ctx := context.Background()
	project, root := t.TempDir(), t.TempDir()
	captured := make(chan runner.Request, 1)
	s := serviceForTest(t, reviewerFunc(func(ctx context.Context, req runner.Request) (runner.Result, error) {
		captured <- req
		result := goodResult()
		result.Enforcement = runner.NormalUserPermissions
		return result, nil
	}))
	type reviewRequest struct{ prompt, evidenceDir string }
	neon := make(chan reviewRequest, 1)
	m, err := pairedreview.Open(root, func(ctx context.Context, dir, prompt, input, evidenceDir string) (string, string, error) {
		neon <- reviewRequest{prompt: prompt, evidenceDir: evidenceDir}
		<-ctx.Done()
		return "", "", ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = pairedreview.Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetPairedReviews(m); err != nil {
		t.Fatal(err)
	}
	r := beginForTest(t, s, BeginInput{Context: "Identify requirements for exporting a report.", RepositoryPath: project})
	in := ReviewInput{r.ID, "private Codex assessment"}
	if _, err = s.Review(ctx, in); err != nil {
		t.Fatal(err)
	}
	r = waitState(t, s, r.ID, "reviewed")
	var req runner.Request
	select {
	case req = <-captured:
	default:
		t.Fatalf("Claude was never called: %s", r.Error)
	}
	if r.Run.SourceCoverage != runner.NormalSourceCoverage || req.NormalProject != project || req.ReadOnly || req.CWD != r.Snapshot.Path || !strings.Contains(req.Prompt, r.Snapshot.Path) || strings.Contains(req.Prompt, in.CodexAssessment) {
		t.Fatalf("Claude did not receive the normal independent review: %+v", req)
	}
	select {
	case got := <-neon:
		if got.evidenceDir != r.Snapshot.Path || !strings.Contains(got.prompt, r.Snapshot.Path) || strings.Contains(got.prompt, in.CodexAssessment) {
			t.Fatal("Neon received the wrong requirements input")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("optional review did not start")
	}
	if _, err = s.Review(ctx, in); err != nil {
		t.Fatal(err)
	}
	status, err := m.Status(ctx, "requirements", r.ID, 1)
	if err != nil || status.Status != "running" || status.SourceHash != r.Snapshot.Hash {
		t.Fatalf("wrong advisory binding: %+v, %v", status, err)
	}
	reconcile := ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, FinalAssessment: "Requirements confirmed.", Gate: "READY TO PLAN"}
	if err = os.WriteFile(filepath.Join(project, "changed.go"), []byte("package changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Reconcile(ctx, reconcile); err == nil || !strings.Contains(err.Error(), "source changed") {
		t.Fatalf("consumed stale normal review: %v", err)
	}
	if err = os.Remove(filepath.Join(project, "changed.go")); err != nil {
		t.Fatal(err)
	}
	r, err = s.Reconcile(ctx, reconcile)
	if err != nil || r.Status != "reconciled" {
		t.Fatalf("unfinished advisory blocked gate: %s %v", r.Status, err)
	}
	if _, err = s.Cancel(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	status, err = m.Status(ctx, "requirements", r.ID, 1)
	if err != nil || status.Status != "canceled" {
		t.Fatalf("cancel did not reach an outstanding advisory: %+v, %v", status, err)
	}
}

func TestPairedRequirementsRejectsSourceChangesDuringBothReviews(t *testing.T) {
	for _, tc := range []struct {
		name, state, why string
		change           func(string) error
	}{
		{"changed", "source_changed", "source changed", func(p string) error { return os.WriteFile(filepath.Join(p, "new.go"), []byte("package changed"), 0600) }},
		{"unavailable", "unverifiable", "verify live project source", func(p string) error { return os.Rename(p, p+"-moved") }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx := context.Background()
			project, root := filepath.Join(t.TempDir(), "project"), t.TempDir()
			if err := os.Mkdir(project, 0700); err != nil {
				t.Fatal(err)
			}
			claudeStarted, neonStarted, finish := make(chan struct{}), make(chan struct{}), make(chan struct{})
			s := serviceForTest(t, reviewerFunc(func(ctx context.Context, req runner.Request) (runner.Result, error) {
				release, e := req.BeforeStart()
				if e != nil {
					return runner.Result{}, e
				}
				close(claudeStarted)
				release()
				select {
				case <-finish:
				case <-ctx.Done():
					return runner.Result{}, ctx.Err()
				}
				out := goodResult()
				out.Enforcement = runner.NormalUserPermissions
				return out, nil
			}))
			m, err := pairedreview.Open(root, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
				close(neonStarted)
				select {
				case <-finish:
				case <-ctx.Done():
					return "", "", ctx.Err()
				}
				return "An opinion based on stale input.", runner.NeonHighModel, nil
			})
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			if _, err = pairedreview.Configure(root, project, "enable"); err != nil {
				t.Fatal(err)
			}
			if err = s.SetPairedReviews(m); err != nil {
				t.Fatal(err)
			}
			r := beginForTest(t, s, BeginInput{Context: "Review the current requirements.", RepositoryPath: project})
			if _, err = s.Review(ctx, ReviewInput{r.ID, "Current Codex assessment."}); err != nil {
				t.Fatal(err)
			}
			for _, start := range []chan struct{}{claudeStarted, neonStarted} {
				select {
				case <-start:
				case <-time.After(5 * time.Second):
					t.Fatal("both reviewers must see the original project")
				}
			}
			if err = tc.change(project); err != nil {
				t.Fatal(err)
			}
			close(finish)
			r = waitState(t, s, r.ID, "failed")
			if r.ClaudeAssessment != nil || !strings.Contains(r.Error, tc.why) {
				t.Fatalf("Claude evidence remained usable: %+v", r)
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, e := m.Status(ctx, "requirements", r.ID, 1)
				if e != nil {
					t.Fatal(e)
				}
				if status.Status == tc.state && status.Report == "" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("wrong Neon evidence after project change: %+v", status)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestSupersededRequirementsStopOutstandingNeon(t *testing.T) {
	ctx := context.Background()
	project, root := t.TempDir(), t.TempDir()
	s := serviceForTest(t, reviewerFunc(func(context.Context, runner.Request) (runner.Result, error) { return goodResult(), nil }))
	started, stopped := make(chan struct{}), make(chan struct{})
	m, err := pairedreview.Open(root, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return "", "", ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = pairedreview.Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetPairedReviews(m); err != nil {
		t.Fatal(err)
	}
	old := beginForTest(t, s, BeginInput{Context: "Initial request", RepositoryPath: project})
	if _, err = s.Review(ctx, ReviewInput{old.ID, "Initial Codex review."}); err != nil {
		t.Fatal(err)
	}
	_ = waitState(t, s, old.ID, "reviewed")
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("optional review did not start")
	}
	replacement := beginForTest(t, s, BeginInput{Context: "Updated request", PreviousID: old.ID})
	if replacement.PreviousID != old.ID {
		t.Fatal("replacement was not saved")
	}
	status, err := m.Status(ctx, "requirements", old.ID, 1)
	if err != nil || status.Status != "canceled" {
		t.Fatalf("advisory on superseded record was not canceled: %+v %v", status, err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("superseded Neon process was not stopped")
	}
}
