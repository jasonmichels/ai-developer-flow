package consultation

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

type testRunner func(context.Context, runner.Request) (runner.Result, error)

func (f testRunner) Run(ctx context.Context, req runner.Request) (runner.Result, error) {
	return f(ctx, req)
}

type testEvidence func(context.Context, TaskRef) (TaskEvidence, error)

func (f testEvidence) ResolveConsultationEvidence(ctx context.Context, ref TaskRef) (TaskEvidence, error) {
	return f(ctx, ref)
}

func openService(t *testing.T, dir string, r Reviewer, e EvidenceReader) *Service {
	t.Helper()
	s, err := Open(dir, r, e)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.Close()
		paths, _ := filepath.Glob(filepath.Join(s.data, "snapshots", "review-*"))
		for _, path := range paths {
			_ = workspace.RemoveSnapshot(path)
		}
	})
	return s
}

func signalLaunch(req runner.Request) error {
	release, err := req.BeforeStart()
	if err != nil {
		return err
	}
	release()
	return req.OnStarted()
}

func resultFor(req runner.Request) runner.Result {
	fields := strings.Fields(req.Prompt)
	body, _ := json.Marshal(Answer{InputHash: fields[len(fields)-1], Answer: "Compare the two cases.", Evidence: []string{"The supplied question"}, Limitations: []string{}})
	return runner.Result{Completed: true, Output: string(body), LaunchState: runner.LaunchStarted}
}

func waitForStatus(t *testing.T, s *Service, id, want string) Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		r, err := s.Status(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Status == want {
			return r
		}
		if r.Status != "running" || time.Now().After(deadline) {
			t.Fatalf("status %s, want %s, error %s", r.Status, want, r.Error)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func TestStandaloneConsultationBindsAnswerAndReplaysRequests(t *testing.T) {
	var calls atomic.Int32
	r := testRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		call := calls.Add(1)
		if req.Provider != "claude" || req.Role != "consultation" || !req.ReadOnly || req.Timeout != 15*time.Minute || req.OutputLimit != runner.DefaultOutputLimit {
			return runner.Result{}, errors.New("unexpected runner permissions or bounds")
		}
		context, err := os.ReadFile(filepath.Join(req.CWD, "supplied-context.md"))
		if err != nil || string(context) != "ticket scope; bearer [REDACTED]" {
			return runner.Result{}, errors.New("missing bounded context or token was not redacted")
		}
		if call > 1 {
			previous, err := os.ReadFile(filepath.Join(req.CWD, "prior-answer.json"))
			if err != nil || !strings.Contains(string(previous), "Compare the two cases.") {
				return runner.Result{}, errors.New("follow-up lost its prior answer")
			}
		}
		if err := signalLaunch(req); err != nil {
			return runner.Result{}, err
		}
		return resultFor(req), nil
	})
	s := openService(t, t.TempDir(), r, nil)
	in := StartInput{RequestID: "initial", Question: "Which edge is missing?", Context: "ticket scope; bearer 1234567890123456"}
	first, err := s.Start(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	done := waitForStatus(t, s, first.ID, "completed")
	if done.Answer == nil || done.Answer.InputHash != done.Attempts[0].InputHash || done.Freshness != "context_only" || done.Used != 1 || done.Allowance != 1 || done.Uncertain != 0 {
		t.Fatalf("incorrect completed state: %+v", done)
	}
	replay, err := s.Start(t.Context(), in)
	if err != nil || replay.ID != done.ID || calls.Load() != 1 {
		t.Fatalf("start replay: %s, %v, calls %d", replay.ID, err, calls.Load())
	}
	in.Question = "A different question"
	if _, err = s.Start(t.Context(), in); err == nil {
		t.Fatal("contradictory duplicate request accepted")
	}
	continuation := ContinueInput{ID: done.ID, ExpectedRevision: done.Revision, RequestID: "followup", Question: "What is the simplest check?"}
	if _, err = s.Continue(t.Context(), continuation); err == nil {
		t.Fatal("follow-up without user instruction accepted")
	}
	continuation.UserInstruction = "Ask Claude what the simplest check is"
	if _, err = s.Continue(t.Context(), continuation); err != nil {
		t.Fatal(err)
	}
	done = waitForStatus(t, s, first.ID, "completed")
	if done.Used != 2 || done.Allowance != 2 || len(done.Attempts) != 2 || done.Attempts[1].AdditionalCalls != 1 {
		t.Fatalf("wrong follow-up accounting: %+v", done)
	}
	replay, err = s.Continue(t.Context(), continuation)
	if err != nil || replay.Used != 2 || calls.Load() != 2 {
		t.Fatalf("follow-up replay repeated grant or model call: %+v %v", replay, err)
	}
	artifact := done.Attempts[1].AnswerArtifact
	if err = os.WriteFile(artifact, []byte(`{"input_hash":"forged"}`), 0600); err != nil {
		t.Fatal(err)
	}
	done, err = s.Status(t.Context(), first.ID)
	if err != nil || done.Answer != nil || done.Freshness != "unavailable" {
		t.Fatalf("changed retained answer displayed as verified: %+v %v", done, err)
	}
}

func TestTaskConsultationDistinguishesSavedAndCurrentSource(t *testing.T) {
	project, snapshotRoot := t.TempDir(), t.TempDir()
	file := filepath.Join(project, "case.txt")
	if err := os.WriteFile(file, []byte("old behavior"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := workspace.New(snapshotRoot).RequirementsSnapshot(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.RemoveSnapshot(saved.Path) })
	if err = os.WriteFile(file, []byte("manual edit"), 0600); err != nil {
		t.Fatal(err)
	}
	ref := TaskRef{Stage: "implementation", ID: strings.Repeat("a", 32)}
	var version atomic.Int32
	reader := testEvidence(func(_ context.Context, got TaskRef) (TaskEvidence, error) {
		if got != ref {
			return TaskEvidence{}, errors.New("wrong task selection")
		}
		identity := "saved-version"
		if version.Load() != 0 {
			identity = "updated-version"
		}
		return TaskEvidence{Identity: identity, RepositoryPath: project, Snapshot: saved, Documents: map[string][]byte{"plan.md": []byte("saved documentation")}}, nil
	})
	var calls atomic.Int32
	reviewer := testRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		want := "old behavior"
		if calls.Add(1) > 1 {
			want = "manual edit"
		}
		b, err := os.ReadFile(filepath.Join(req.CWD, "source", "case.txt"))
		if err != nil || string(b) != want || req.CWD == project {
			return runner.Result{}, errors.New("wrong source sent to Claude")
		}
		b, err = os.ReadFile(filepath.Join(req.CWD, "task", "plan.md"))
		if err != nil || string(b) != "saved documentation" {
			return runner.Result{}, errors.New("saved plan was not supplied")
		}
		if err := signalLaunch(req); err != nil {
			return runner.Result{}, err
		}
		return resultFor(req), nil
	})
	s := openService(t, t.TempDir(), reviewer, reader)
	in := StartInput{RequestID: "saved", Question: "Assess this", Task: &ref, WorkspacePath: project}
	if _, err := s.Start(t.Context(), in); err == nil {
		t.Fatal("a linked task accepted an arbitrary workspace override")
	}
	in.WorkspacePath = ""
	first, err := s.Start(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	done := waitForStatus(t, s, first.ID, "completed")
	if done.Freshness != "historical" || done.Attempts[0].SourceHash != saved.Hash || done.Answer == nil {
		t.Fatalf("old advice not labeled historical: %+v", done)
	}
	in.RequestID, in.UseCurrentSource = "current", true
	second, err := s.Start(t.Context(), in)
	if err != nil {
		t.Fatal(err)
	}
	done = waitForStatus(t, s, second.ID, "completed")
	a := done.Attempts[0]
	if done.Freshness != "current" || a.SourceMode != "workspace" || a.SourceHash == saved.Hash || len(a.EvidenceLimits) == 0 || a.TaskIdentity != "saved-version" {
		t.Fatalf("manual edits not captured as distinct evidence: %+v", done)
	}
	version.Store(1)
	done, err = s.Status(t.Context(), second.ID)
	if err != nil || done.Freshness != "historical" || done.Answer == nil {
		t.Fatalf("changed linked evidence was not disclosed: %+v %v", done, err)
	}
}

func TestCrossClientCancelAndFailedOwnerRetainLaunchAccounting(t *testing.T) {
	for _, crossCancel := range []bool{true, false} {
		t.Run(map[bool]string{true: "cancel", false: "close"}[crossCancel], func(t *testing.T) {
			var calls atomic.Int32
			started, stopped := make(chan struct{}), make(chan struct{})
			reviewer := testRunner(func(ctx context.Context, req runner.Request) (runner.Result, error) {
				calls.Add(1)
				if err := signalLaunch(req); err != nil {
					return runner.Result{}, err
				}
				close(started)
				<-ctx.Done()
				close(stopped)
				return runner.Result{LaunchState: runner.LaunchStarted, Canceled: true}, ctx.Err()
			})
			data := t.TempDir()
			s := openService(t, data, reviewer, nil)
			first, err := s.Start(t.Context(), StartInput{RequestID: "first", Question: "Check this"})
			if err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("reviewer did not launch")
			}
			other := openService(t, data, reviewer, nil)
			status := "interrupted"
			if crossCancel {
				status = "canceled"
				if _, err := other.Cancel(t.Context(), first.ID); err != nil {
					t.Fatal(err)
				}
			} else if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			select {
			case <-stopped:
			case <-time.After(5 * time.Second):
				t.Fatal("cancellation did not reach worker")
			}
			done := waitForStatus(t, other, first.ID, status)
			if done.Used != 1 || done.Uncertain != 0 || calls.Load() != 1 || done.Answer != nil {
				t.Fatalf("unexpected canceled/interrupted accounting: %+v, launches %d", done, calls.Load())
			}
		})
	}
}

func TestHistoricalTaskEvidenceWithMatchingWorkspaceBytes(t *testing.T) {
	project := t.TempDir()
	if err := os.WriteFile(filepath.Join(project, "case.txt"), []byte("existing source"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := workspace.New(t.TempDir()).RequirementsSnapshot(t.Context(), project)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.RemoveSnapshot(saved.Path) })
	reader := testEvidence(func(context.Context, TaskRef) (TaskEvidence, error) {
		return TaskEvidence{Identity: "superseded-version", RepositoryPath: project, Snapshot: saved, Historical: true}, nil
	})
	reviewer := testRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		manifest, err := os.ReadFile(filepath.Join(req.CWD, "evidence.json"))
		if err != nil || !strings.Contains(string(manifest), `"historical_task": true`) {
			return runner.Result{}, errors.New("historical task status was omitted from review evidence")
		}
		if err = signalLaunch(req); err != nil {
			return runner.Result{}, err
		}
		return resultFor(req), nil
	})
	s := openService(t, t.TempDir(), reviewer, reader)
	ref := TaskRef{Stage: "requirements", ID: strings.Repeat("a", 32)}
	for _, tc := range []struct {
		name, wantFreshness string
		currentSource       bool
	}{
		{name: "saved", wantFreshness: "historical"},
		{name: "working source", wantFreshness: "current", currentSource: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, err := s.Start(t.Context(), StartInput{RequestID: tc.name, Question: "Verify this", Task: &ref, UseCurrentSource: tc.currentSource})
			if err != nil {
				t.Fatal(err)
			}
			done := waitForStatus(t, s, r.ID, "completed")
			if done.Freshness != tc.wantFreshness || !strings.Contains(done.FreshnessNote, "historical") || !done.Attempts[0].HistoricalTask || done.Attempts[0].SourceHash != saved.Hash {
				t.Fatalf("matching bytes obscured historical task evidence: %+v", done)
			}
		})
	}
}

func TestStatusRecoversUnresolvedLaunchReservation(t *testing.T) {
	var calls atomic.Int32
	r := testRunner(func(context.Context, runner.Request) (runner.Result, error) {
		calls.Add(1)
		return runner.Result{}, errors.New("unexpected retry")
	})
	s := openService(t, t.TempDir(), r, nil)
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	rec := Record{ID: id, Allowance: 1, CreatedAt: time.Now().UTC()}
	a, err := s.prepare(t.Context(), rec, "start-key", "hash", "Question", "", "", 0)
	if err != nil {
		t.Fatal(err)
	}
	rec.Attempts = []Attempt{a}
	// Simulate termination after the reservation commit and before launch
	// accounting. No process retains the advisory job lock.
	if err := s.save(t.Context(), &rec, true); err != nil {
		t.Fatal(err)
	}
	done := waitForStatus(t, s, id, "interrupted")
	if done.Used != 1 || done.Uncertain != 1 || calls.Load() != 0 || done.Attempts[0].LaunchState != "unknown" {
		t.Fatalf("uncertain reservation dropped or relaunched: %+v", done)
	}
}

func TestRunRejectsTamperedBundle(t *testing.T) {
	r := testRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		if err := signalLaunch(req); err != nil {
			return runner.Result{}, err
		}
		question := filepath.Join(req.CWD, "question.md")
		if err := os.Chmod(question, 0600); err != nil {
			return runner.Result{}, err
		}
		if err := os.WriteFile(question, []byte("tampered question"), 0600); err != nil {
			return runner.Result{}, err
		}
		return resultFor(req), nil
	})
	s := openService(t, t.TempDir(), r, nil)
	first, err := s.Start(t.Context(), StartInput{RequestID: "first", Question: "Check this"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitForStatus(t, s, first.ID, "failed")
	if done.Used != 1 || done.Answer != nil || !strings.Contains(done.Error, "review bundle") {
		t.Fatalf("tampered current answer accepted: %+v", done)
	}
}

func TestRetryNeedsFiniteGrantOnlyWhenPriorAttemptWasSpent(t *testing.T) {
	for _, spent := range []bool{true, false} {
		name := "reuse unspent reservation"
		if spent {
			name = "require a grant after launch"
		}
		t.Run(name, func(t *testing.T) {
			var calls atomic.Int32
			r := testRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
				if calls.Add(1) == 1 && !spent {
					return runner.Result{LaunchState: runner.LaunchNotStarted}, errors.New("authentication unavailable")
				}
				if err := signalLaunch(req); err != nil {
					return runner.Result{}, err
				}
				if calls.Load() == 1 {
					return runner.Result{LaunchState: runner.LaunchStarted, TimedOut: true}, errors.New("timeout")
				}
				return resultFor(req), nil
			})
			s := openService(t, t.TempDir(), r, nil)
			first, err := s.Start(t.Context(), StartInput{RequestID: "first", Question: "Check this"})
			if err != nil {
				t.Fatal(err)
			}
			failed := waitForStatus(t, s, first.ID, "failed")
			retry := ContinueInput{ID: first.ID, ExpectedRevision: failed.Revision, RequestID: "retry", UserInstruction: "Retry the same question"}
			want := 1
			if spent {
				if _, err = s.Continue(t.Context(), retry); err == nil || calls.Load() != 1 {
					t.Fatal("spent attempt retried without a finite grant")
				}
				retry.AdditionalCalls = 1
				want = 2
			}
			if _, err = s.Continue(t.Context(), retry); err != nil {
				t.Fatal(err)
			}
			done := waitForStatus(t, s, first.ID, "completed")
			if done.Used != want || done.Allowance != want || calls.Load() != 2 {
				t.Fatalf("retry lost or reset usage: %+v", done)
			}
		})
	}
}

func TestParseAnswerRejectsMismatchedOrAmbiguousResult(t *testing.T) {
	for _, body := range []string{
		`{"input_hash":"wrong","answer":"ok","evidence":[],"limitations":[]}`,
		`{"input_hash":"expected","input_hash":"expected","answer":"ok","evidence":[],"limitations":[]}`,
		`{"input_hash":"expected","answer":"ok","evidence":[],"limitations":[],"endorsed":true}`,
		`{"input_hash":"expected","answer":"ok","evidence":[],"limitations":null}`,
		`{"input_hash":"expected","answer":"ok","evidence":[null],"limitations":[]}`,
		`{"input_hash":"expected","answer":"ok","evidence":[],"limitations":[]} {}`,
	} {
		if _, err := parseAnswer(body, "expected"); err == nil {
			t.Errorf("invalid answer accepted: %s", body)
		}
	}
}
