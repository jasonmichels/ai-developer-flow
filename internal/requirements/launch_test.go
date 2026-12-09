package requirements

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
)

// The fake pauses after CLI preflight and before its OS start callback. Stop
// from an independent service so an in-process mutex alone cannot pass.
func TestRequirementsStopWinsBeforeLaunch(t *testing.T) {
	for _, stop := range []string{"cancel", "supersede", "close", "invalid evidence"} {
		t.Run(stop, func(t *testing.T) {
			ctx, done := context.WithTimeout(context.Background(), 10*time.Second)
			defer done()
			entered, proceed := make(chan struct{}), make(chan struct{})
			var unblock sync.Once
			resume := func() { unblock.Do(func() { close(proceed) }) }
			defer resume()
			var claude, neon atomic.Int32
			s := serviceForTest(t, reviewerFunc(func(_ context.Context, r runner.Request) (runner.Result, error) {
				close(entered)
				select {
				case <-proceed:
				case <-ctx.Done():
					return runner.Result{}, ctx.Err()
				}
				if r.BeforeStart != nil {
					release, err := r.BeforeStart()
					if release != nil {
						defer release()
					}
					if err != nil {
						return runner.Result{LaunchState: runner.LaunchNotStarted}, err
					}
				}
				claude.Add(1)
				return goodResult(), nil
			}))
			peer, err := Open(s.data, s.reviewer)
			if err != nil {
				t.Fatal(err)
			}
			defer peer.Close()
			root, project := t.TempDir(), t.TempDir()
			run := func(context.Context, string, string, string, string) (string, string, error) {
				neon.Add(1)
				return "finding", runner.NeonHighModel, nil
			}
			m, err := pairedreview.Open(root, run)
			if err != nil {
				t.Fatal(err)
			}
			defer m.Close()
			observer, err := pairedreview.Open(root, run)
			if err != nil {
				t.Fatal(err)
			}
			defer observer.Close()
			if _, err = pairedreview.Configure(root, project, "enable"); err != nil {
				t.Fatal(err)
			}
			if err = s.SetPairedReviews(m); err != nil {
				t.Fatal(err)
			}
			if err = peer.SetPairedReviews(observer); err != nil {
				t.Fatal(err)
			}
			record := beginForTest(t, s, BeginInput{Context: "Review this requirement.", RepositoryPath: project})
			if _, err = s.Review(ctx, ReviewInput{record.ID, "Initial Codex assessment."}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-entered:
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			var closed chan error
			want, formal := "canceled", "canceled"
			switch stop {
			case "cancel":
				if _, err = peer.Cancel(ctx, record.ID); err != nil {
					t.Fatal(err)
				}
			case "supersede":
				formal = "superseded"
				if _, err = peer.Begin(ctx, BeginInput{Context: "Corrected requirements.", PreviousID: record.ID}); err != nil {
					t.Fatal(err)
				}
			case "close":
				want, formal = "interrupted", "interrupted"
				closed = make(chan error, 1)
				go func() { closed <- s.Close() }()
				select {
				case <-s.ctx.Done():
				case <-ctx.Done():
					t.Fatal(ctx.Err())
				}
			case "invalid evidence":
				want, formal = "failed", "failed"
				if err := os.WriteFile(filepath.Join(project, "changed.txt"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			resume()
			s.wg.Wait()
			if closed != nil {
				if err := <-closed; err != nil {
					t.Fatal(err)
				}
			}
			record, err = peer.Status(ctx, record.ID)
			if err != nil || record.Status != formal {
				t.Fatalf("formal stage %s %v, expected %s", record.Status, err, formal)
			}
			result, err := observer.Status(ctx, "requirements", record.ID, 1)
			if err != nil || result.Status != want || claude.Load() != 0 || neon.Load() != 0 {
				t.Fatalf("stop=%s status=%+v err=%v claude=%d neon=%d", stop, result, err, claude.Load(), neon.Load())
			}
		})
	}
}

// An accepted launch holds its authorization lease through process creation.
// Cancel from the other service cannot win while the launcher holds that lease.
func TestRequirementsLaunchLeaseExcludesCancellation(t *testing.T) {
	ctx, done := context.WithTimeout(context.Background(), 8*time.Second)
	defer done()
	held, proceed := make(chan struct{}), make(chan struct{})
	var unblock sync.Once
	resume := func() { unblock.Do(func() { close(proceed) }) }
	defer resume()
	s := serviceForTest(t, reviewerFunc(func(run context.Context, r runner.Request) (runner.Result, error) {
		if r.BeforeStart == nil {
			return runner.Result{}, errors.New("no launch check")
		}
		release, err := r.BeforeStart()
		if err != nil {
			return runner.Result{}, err
		}
		close(held)
		select {
		case <-proceed:
		case <-ctx.Done():
			release()
			return runner.Result{}, ctx.Err()
		}
		release()
		select {
		case <-run.Done():
			return runner.Result{}, run.Err()
		case <-ctx.Done():
			return runner.Result{}, ctx.Err()
		}
	}))
	peer, err := Open(s.data, s.reviewer)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	r := beginForTest(t, s, BeginInput{Context: "Test launch lease."})
	if _, err = s.Review(ctx, ReviewInput{r.ID, "Initial review."}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-held:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	limited, stop := context.WithTimeout(ctx, 40*time.Millisecond)
	_, err = peer.Cancel(limited, r.ID)
	stop()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("cancel took a held launch lease: %v", err)
	}
	resume()
	if _, err = peer.Cancel(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
}
