package implementation

import (
	"context"
	"testing"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
)

// Begin with a real formal attempt and leave its optional provider waiting,
// so each accepted operation exercises the same save path as a live checkout.
func TestImplementationSupersessionByAcceptedInputs(t *testing.T) {
	for _, kind := range []string{"candidate", "contract", "edit", "check_and_repair", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			ctx := context.Background()
			s, r, contracts := coreFixture(t)
			s.reviewer = reviewTestRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
				release, e := req.BeforeStart()
				if e != nil {
					return runner.Result{LaunchState: runner.LaunchNotStarted}, e
				}
				release()
				if e = req.OnStarted(); e != nil {
					return runner.Result{LaunchState: runner.LaunchStarted}, e
				}
				out, e := reviewOutput(req)
				return runner.Result{LaunchState: runner.LaunchStarted, Completed: true, Output: out}, e
			})
			r = fixtureCheck(t, s, r, "unit", "passed", "")
			r = fixtureCheck(t, s, r, "edge", "passed", "")
			r = fixtureUpdate(t, s, r, nil)
			oldHash := current(r).InputHash
			started := make(chan struct{})
			m, e := pairedreview.Open(s.data, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
				close(started)
				<-ctx.Done()
				return "", runner.NeonHighModel, ctx.Err()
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
			if _, e = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "formal"}); e != nil {
				t.Fatal(e)
			}
			r = awaitReview(t, s, r.ID)
			if r.Status != "reviewed" {
				t.Fatalf("formal result %s: %s", r.Status, r.Error)
			}
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("advisory did not start")
			}
			assertState := func(want string) {
				t.Helper()
				a, e := m.Status(ctx, "implementation", r.ID, 1)
				if e != nil || a.Status != want {
					t.Fatalf("%+v, err %v, want %s", a, e, want)
				}
			}
			assertState("running")
			switch kind {
			case "candidate":
				r = fixtureUpdate(t, s, r, nil)
				if h := current(r).InputHash; h != oldHash {
					t.Fatalf("fixture should recapture identical candidate: %s vs %s", h, oldHash)
				}
				assertState("running")
				r, e = s.Update(ctx, UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "different", ScopeReason: "Changed review evidence."})
				if e != nil {
					t.Fatal(e)
				}
			case "contract":
				contracts.contract.Generation++
				contracts.contract.Plan.InputHash = "revised-contract"
				r, e = s.Rebind(ctx, RebindInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "rebind", PlanID: contracts.contract.PlanID, RequirementsID: contracts.contract.Requirements.ID, InputHash: contracts.contract.Plan.InputHash, UserInstruction: "Use this newly agreed contract.", Checks: r.Checks})
				if e != nil {
					t.Fatal(e)
				}
			case "edit":
				r = fixtureIntent(t, s, r, "edit", "", "", map[string]string{"new.txt": "absent"})
			case "check_and_repair":
				r = fixtureCheck(t, s, r, "unit", "failed", "")
				assertState("running")
				r = fixtureIntent(t, s, r, "repair_cycle", "", "", nil)
				assertState("running")
				return
			case "cancel":
				r, e = s.Cancel(ctx, r.ID)
				if e != nil {
					t.Fatal(e)
				}
			}
			assertState("canceled")
		})
	}
}
