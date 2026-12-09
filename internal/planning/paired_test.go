package planning

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
)

func TestPairedPlanningMissingAgyStillUsesNormalClaude(t *testing.T) {
	ctx := context.Background()
	captured := make(chan runner.Request, 1)
	f := newFixture(t, testReviewer(func(_ context.Context, req runner.Request) (runner.Result, error) {
		captured <- req
		out, e := assessmentResult(req, true)
		out.Enforcement = runner.NormalUserPermissions
		return out, e
	}), false)
	var neonCalls atomic.Int32
	attached := make(chan string, 1)
	m, err := pairedreview.Open(f.data, func(_ context.Context, _, _, _, evidenceDir string) (string, string, error) {
		attached <- evidenceDir
		neonCalls.Add(1)
		return "", "", runner.ErrNeonMissing
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	if _, err = pairedreview.Configure(f.data, f.source, "enable"); err != nil {
		t.Fatal(err)
	}
	if err = f.s.SetPairedReviews(m); err != nil {
		t.Fatal(err)
	}
	r := beginPlan(t, f)
	in := ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "pair-review"}
	if _, err = f.s.Review(ctx, in); err != nil {
		t.Fatal(err)
	}
	r = waitFinished(t, f.s, r.ID)
	var req runner.Request
	select {
	case req = <-captured:
	default:
		t.Fatalf("Claude was never called: %s", r.Error)
	}
	if len(r.Attempts) != 1 || r.Attempts[0].Run.SourceCoverage != runner.NormalSourceCoverage || r.Status != "reviewed" || r.Used != 1 || r.Allowance != 3 || req.ReadOnly || req.NormalProject != f.source || !strings.Contains(req.Prompt, current(r).Snapshot.Path) {
		t.Fatalf("wrong formal plan result: %s, %s, used %d, cwd %q", r.Status, r.Error, r.Used, req.NormalProject)
	}
	r = reconcilePlan(t, f.s, r, "pair-reconcile", true, nil)
	if r.Status != "agreed" {
		t.Fatalf("missing agy affected plan agreement: %s", r.Status)
	}
	if _, err = f.s.Review(ctx, in); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-attached:
		if got != current(r).Snapshot.Path {
			t.Fatalf("wrong Neon evidence directory %q, want %q", got, current(r).Snapshot.Path)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("optional reviewer did not receive its evidence directory")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		status, err := m.Status(ctx, "planning", r.ID, 1)
		if err != nil {
			t.Fatal(err)
		}
		if status.Status == "skipped" && status.InputHash == currentHash(t, r) && neonCalls.Load() == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("missing agy was not skipped: %+v, calls %d", status, neonCalls.Load())
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestPairedPlanLaunchRechecksInputEvenWhenClaudeIsMissing(t *testing.T) {
	for _, missing := range []bool{false, true} {
		name := "stale_at_before_start"
		if missing {
			name = "missing_claude"
		}
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			f := newFixture(t, testReviewer(func(_ context.Context, req runner.Request) (runner.Result, error) {
				if missing {
					return runner.Result{LaunchState: runner.LaunchNotStarted}, errors.New("Claude executable unavailable")
				}
				if e := os.WriteFile(filepath.Join(req.NormalProject, "changed.go"), []byte("package changed"), 0600); e != nil {
					return runner.Result{}, e
				}
				release, e := req.BeforeStart()
				if release != nil {
					release()
				}
				return runner.Result{LaunchState: runner.LaunchNotStarted}, e
			}), false)
			var calls atomic.Int32
			m, e := pairedreview.Open(f.data, func(context.Context, string, string, string, string) (string, string, error) {
				calls.Add(1)
				return "reviewed", runner.NeonHighModel, nil
			})
			if e != nil {
				t.Fatal(e)
			}
			defer m.Close()
			if _, e = pairedreview.Configure(f.data, f.source, "enable"); e != nil {
				t.Fatal(e)
			}
			if e = f.s.SetPairedReviews(m); e != nil {
				t.Fatal(e)
			}
			r := beginPlan(t, f)
			if _, e = f.s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "pair-review"}); e != nil {
				t.Fatal(e)
			}
			r = waitFinished(t, f.s, r.ID)
			if len(r.Attempts) != 1 || r.Attempts[0].Review != nil || r.Used != 0 || r.Attempts[0].LaunchState != "not_started" {
				t.Fatalf("wrong formal launch: %+v", r)
			}
			want := "failed"
			var wantCalls int32
			if missing {
				want = "completed"
				wantCalls = 1
			}
			deadline := time.Now().Add(5 * time.Second)
			for {
				status, e := m.Status(ctx, "planning", r.ID, 1)
				if e != nil {
					t.Fatal(e)
				}
				if status.Status == want && calls.Load() == wantCalls {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("advisory launch: %+v, calls %d", status, calls.Load())
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}
