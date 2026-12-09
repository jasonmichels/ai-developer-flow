package implementation

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/planning"
	"developeragent/internal/runner"
)

func TestPairedImplementationKeepsNeonOutOfFormalFindings(t *testing.T) {
	ctx := context.Background()
	captured := make(chan runner.Request, 1)
	s, r := reviewFixture(t, reviewTestRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		captured <- req
		release, err := req.BeforeStart()
		if err != nil {
			return runner.Result{LaunchState: runner.LaunchNotStarted}, err
		}
		release()
		if err = req.OnStarted(); err != nil {
			return runner.Result{LaunchState: runner.LaunchStarted}, err
		}
		output, err := reviewOutput(req)
		return runner.Result{LaunchState: runner.LaunchStarted, Completed: true, Output: output, Enforcement: runner.NormalUserPermissions}, err
	}))
	const opinion = "Advisory objection about this implementation."
	attached := make(chan string, 1)
	m, err := pairedreview.Open(s.data, func(_ context.Context, _, _, _, evidenceDir string) (string, string, error) {
		attached <- evidenceDir
		return opinion, runner.NeonHighModel, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = pairedreview.Configure(s.data, r.RepositoryPath, "enable"); err != nil {
		t.Fatal(err)
	}
	if err = s.SetPairedReviews(m); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "pair-review"}); err != nil {
		t.Fatal(err)
	}
	r = awaitReview(t, s, r.ID)
	p := current(r)
	var req runner.Request
	select {
	case req = <-captured:
	default:
		t.Fatalf("Claude was never called: %s", r.Error)
	}
	if req.ReadOnly || req.NormalProject != r.RepositoryPath || req.CWD != p.Bundle.Path || !strings.Contains(req.Prompt, p.Bundle.Path) {
		t.Fatal("live project or frozen bundle missing from normal implementation review")
	}
	if r.Status != "reviewed" || r.Control != "active" || len(r.Attempts) != 1 || r.Attempts[0].Run.SourceCoverage != runner.NormalSourceCoverage || !r.Attempts[0].Review.Endorsed || len(r.Findings) != 0 || r.Used != 1 || r.Allowance != 3 {
		t.Fatalf("wrong formal candidate review: %+v", r)
	}
	select {
	case got := <-attached:
		if got != p.Bundle.Path {
			t.Fatalf("wrong Neon evidence directory %q, want %q", got, p.Bundle.Path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("optional reviewer did not receive its evidence directory")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := m.Status(ctx, "implementation", r.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Status == "completed" && status.InputHash == p.InputHash && status.SourceHash == p.Snapshot.Hash && status.Report == opinion {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing independent Neon assessment: %+v", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

type pairedLaunchPlans struct {
	reviewTestPlans
	stale atomic.Bool
}

func (p *pairedLaunchPlans) ValidateImplementationContract(context.Context, planning.Contract) error {
	if p.stale.Load() {
		return errors.New("contract changed at launch")
	}
	return nil
}

func TestPairedImplementationDoesNotLaunchNeonForStaleContract(t *testing.T) {
	ctx := context.Background()
	plans := &pairedLaunchPlans{}
	s, r := reviewFixture(t, reviewTestRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		// The source bytes remain unchanged. Only the launch-boundary contract check can reject this.
		plans.stale.Store(true)
		release, e := req.BeforeStart()
		if release != nil {
			release()
		}
		return runner.Result{LaunchState: runner.LaunchNotStarted}, e
	}))
	s.plans = plans
	var calls atomic.Int32
	m, e := pairedreview.Open(s.data, func(context.Context, string, string, string, string) (string, string, error) {
		calls.Add(1)
		return "obsolete", runner.NeonHighModel, nil
	})
	if e != nil {
		t.Fatal(e)
	}
	defer m.Close()
	if _, e = pairedreview.Configure(s.data, r.RepositoryPath, "enable"); e != nil {
		t.Fatal(e)
	}
	if e = s.SetPairedReviews(m); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "stale-at-launch"}); e != nil {
		t.Fatal(e)
	}
	r = awaitReview(t, s, r.ID)
	if r.Status != "failed" || !strings.Contains(r.Error, "contract changed at launch") || r.Used != 0 || r.Attempts[0].Review != nil {
		t.Fatalf("candidate review accepted stale contract: %+v", r)
	}
	status, e := m.Status(ctx, "implementation", r.ID, 1)
	if e != nil || status.Status != "failed" || calls.Load() != 0 {
		t.Fatalf("stale contract dispatched an advisory: %+v, calls %d, err %v", status, calls.Load(), e)
	}
}
