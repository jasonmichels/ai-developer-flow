package planning

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
)

func TestSupersedingPlanCancelsOnlyEarlierAdvisories(t *testing.T) {
	ctx := context.Background()
	f := newFixture(t, testReviewer(func(_ context.Context, req runner.Request) (runner.Result, error) { return assessmentResult(req, true) }), false)
	// The CLI shares the manager across stage-specific data directories.
	managerRoot := t.TempDir()
	m, err := pairedreview.Open(managerRoot, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
		<-ctx.Done()
		return "", runner.NeonHighModel, ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = pairedreview.Configure(managerRoot, f.source, "enable"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.SetPairedReviews(m); err != nil {
		t.Fatal(err)
	}
	r := beginPlan(t, f)
	r = reviewPlan(t, f.s, r, "review-one")
	state := func(n int, want string) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for {
			a, err := m.Status(ctx, "planning", r.ID, n)
			if err != nil {
				t.Fatal(err)
			}
			if a.Status == want {
				return
			}
			if time.Now().After(deadline) {
				t.Fatalf("attempt %d: %+v, want %s", n, a, want)
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	state(1, "running") // Claude's completion leaves Neon independent.
	r = updatePlan(t, f.s, r, "unchanged", testPlan, nil)
	state(1, "running")
	changed := UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "change", Plan: testPlan + "\nInclude the boundary check."}
	stale := changed
	stale.ExpectedRevision--
	if _, err = f.s.Update(ctx, stale); err == nil {
		t.Fatal("stale request accepted")
	}
	state(1, "running")
	// Simulate readable advisory rows with permanently failing cancellation writes.
	if _, err = f.s.db.Exec("CREATE TRIGGER refuse_neon_cancel BEFORE UPDATE OF state ON native_neon_reviews WHEN NEW.state='canceled' BEGIN SELECT RAISE(FAIL,'offline'); END"); err != nil {
		t.Fatal(err)
	}
	r, err = f.s.Update(ctx, changed)
	if err != nil {
		t.Fatal(err)
	}
	state(1, "canceled")
	r = reviewPlan(t, f.s, r, "review-two")
	state(2, "running")
	if _, err = f.s.Update(ctx, changed); err != nil {
		t.Fatal(err)
	}
	state(2, "running")
	r, err = f.s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "retry", UserInstruction: "Retry the same input once."})
	if err != nil {
		t.Fatal(err)
	}
	r = reviewPlan(t, f.s, r, "review-three")
	state(2, "canceled")
	state(3, "running")
	r = reconcilePlan(t, f.s, r, "agree", true, nil)
	state(3, "running")
	if err = os.WriteFile(filepath.Join(f.source, "notes.md"), []byte("unrelated observation"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = f.s.Update(ctx, UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "observe", Plan: changed.Plan, UnrelatedChanges: []ChangeReason{{Path: "notes.md", Rationale: "Only the notes changed."}}})
	if err != nil {
		t.Fatal(err)
	}
	state(3, "canceled")
}
