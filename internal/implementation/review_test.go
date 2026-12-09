package implementation

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/planning"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

type reviewTestRunner func(context.Context, runner.Request) (runner.Result, error)

func (f reviewTestRunner) Run(ctx context.Context, r runner.Request) (runner.Result, error) {
	return f(ctx, r)
}

type reviewTestPlans struct{}

func (reviewTestPlans) ImplementationContract(context.Context, string) (planning.Contract, error) {
	return planning.Contract{}, errors.New("unused entry reader")
}
func (reviewTestPlans) ValidateImplementationContract(context.Context, planning.Contract) error {
	return nil
}

func reviewFixture(t *testing.T, reviewer Reviewer) (*Service, Record) {
	t.Helper()
	s, err := Open(t.TempDir(), reviewer, reviewTestPlans{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	source := t.TempDir()
	if err = os.WriteFile(filepath.Join(source, "feature.go"), []byte("package feature\n"), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := s.work.RequirementsSnapshot(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	bundle, err := workspace.ComposeReviewBundle(context.Background(), filepath.Join(s.data, "snapshots"), map[string]workspace.Snapshot{"source": snap, "baseline": snap}, map[string][]byte{})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = s.Close()
		_ = workspace.RemoveSnapshot(bundle.Path)
		_ = workspace.RemoveSnapshot(snap.Path)
	})
	id, err := newID()
	if err != nil {
		t.Fatal(err)
	}
	rubric := "Inspect every requirement and the actual source. Return independent findings."
	r := Record{ID: id, RequirementsRoot: "requirements-root", RepositoryPath: source, Control: "active", Status: "draft", Allowance: 3, RepairLimit: 3, Baseline: snap, SkillHash: digest(rubric)}
	r.Contract = planning.Contract{PlanID: "plan-one", RepositoryPath: source, Requirements: planning.RequirementRef{ID: "requirements-one", Report: "Deliver the feature", Context: "Complete original ticket"}, Plan: planning.PlanVersion{Text: "Implement the approved feature"}, Snapshot: snap}
	r.SkillArtifact, err = s.artifact(id, "code-review-skill", rubric)
	if err != nil {
		t.Fatal(err)
	}
	r.Checks = []CheckSpec{{ID: "acceptance", Required: true, Requirements: []string{"R1"}, PlanReference: "acceptance", Method: "Inspect behavior against R1", Assumptions: "source only", InputScope: "source"}}
	r.Operations = []Operation{{ID: "check-one", Kind: "check", CheckID: "acceptance", Status: "passed", Before: snap, After: snap, Evidence: &RecordInput{Status: "passed", Output: "Observed expected behavior", Method: r.Checks[0].Method}}}
	r.Operations[0].ContractHash = hash(r.Contract)
	r.Candidates = []Candidate{{Number: 1, Snapshot: snap, Bundle: bundle, Checks: r.Checks, CheckIDs: []string{"check-one"}, ContractHash: hash(r.Contract), EvidenceHash: hash(checkEvidence(r)), Coverage: allCoverage(r), CoverageHash: hash(allCoverage(r))}}
	r.Candidates[0].CheckApplicability = checkApplicability(context.Background(), r, snap.Hash)
	if err = s.sealCandidate(&r, &r.Candidates[0]); err != nil {
		t.Fatal(err)
	}
	if err = s.save(context.Background(), &r, true); err != nil {
		t.Fatal(err)
	}
	return s, r
}

func reviewOutput(req runner.Request) (string, error) {
	_, payload, ok := strings.Cut(req.Prompt, "JSON_INPUT:\n")
	if !ok {
		return "", errors.New("missing structured input")
	}
	var input struct {
		InputHash string `json:"input_hash"`
	}
	if err := json.Unmarshal([]byte(payload), &input); err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string]any{"input_hash": input.InputHash, "report": "Reviewed actual candidate and evidence.", "endorsed": true, "findings": []any{}})
	return string(b), err
}

func completeTestReview(ctx context.Context, req runner.Request) (runner.Result, error) {
	if req.Provider != "claude" || req.Role != "code-review" || !req.ReadOnly || req.Timeout != 15*time.Minute || req.OutputLimit != runner.DefaultOutputLimit {
		return runner.Result{}, errors.New("unsafe review request")
	}
	if req.BeforeStart == nil || req.OnStarted == nil {
		return runner.Result{}, errors.New("launch accounting callbacks missing")
	}
	release, err := req.BeforeStart()
	if err != nil {
		return runner.Result{LaunchState: runner.LaunchNotStarted}, err
	}
	release()
	if err = req.OnStarted(); err != nil {
		return runner.Result{LaunchState: runner.LaunchStarted}, err
	}
	output, err := reviewOutput(req)
	return runner.Result{LaunchState: runner.LaunchStarted, Completed: true, Output: output}, err
}

func awaitReview(t *testing.T, s *Service, id string) Record {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		r, err := s.load(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		if r.Control != "running" && len(r.Attempts) > 0 && r.Attempts[len(r.Attempts)-1].FinishedAt.IsZero() == false {
			return r
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("review did not finish")
	return Record{}
}

func TestReviewAssessmentRejectsInvalidOutput(t *testing.T) {
	valid := `{"input_hash":"exact","report":"Evidence","endorsed":true,"findings":[]}`
	if a, err := parseAssessment(valid, "exact"); err != nil || !a.Endorsed {
		t.Fatalf("valid review: %#v %v", a, err)
	}
	for name, raw := range map[string]string{
		"wrong input":      strings.Replace(valid, "exact", "other", 1),
		"missing bool":     strings.Replace(valid, `"endorsed":true,`, "", 1),
		"null bool":        strings.Replace(valid, `"endorsed":true`, `"endorsed":null`, 1),
		"null findings":    strings.Replace(valid, `"findings":[]`, `"findings":null`, 1),
		"unknown field":    strings.Replace(valid, `"report":`, `"extra":true,"report":`, 1),
		"duplicate key":    strings.Replace(valid, `"endorsed":true`, `"endorsed":false,"endorsed":true`, 1),
		"trailing":         valid + ` {}`,
		"codex ownership":  `{"input_hash":"exact","report":"Evidence","endorsed":true,"findings":[{"id":"C1","summary":"x","evidence":"x","material":true,"status":"resolved"}]}`,
		"author supplied":  `{"input_hash":"exact","report":"Evidence","endorsed":true,"findings":[{"id":"new:x","author":"codex","summary":"x","evidence":"x","material":true,"status":"open"}]}`,
		"missing material": `{"input_hash":"exact","report":"Evidence","endorsed":true,"findings":[{"id":"new:x","summary":"x","evidence":"x","status":"open"}]}`,
		"preclosed new":    `{"input_hash":"exact","report":"Evidence","endorsed":true,"findings":[{"id":"new:x","summary":"x","evidence":"x","material":true,"status":"resolved"}]}`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := parseAssessment(raw, "exact"); err == nil {
				t.Fatal("invalid output accepted")
			}
		})
	}
}

func TestReviewFindingLedgerPreservesIndependentObjections(t *testing.T) {
	previous := []Finding{{ID: "F4", Author: "claude", Summary: "Prior", Evidence: "file:4", Material: true, Status: "open"}, {ID: "C1", Author: "codex", Summary: "Independent", Evidence: "file:8", Material: true, Status: "open"}}
	a := &Assessment{Findings: []Finding{{ID: "F4", Author: "claude", Summary: "Reworded", Evidence: "file:4", Material: false, Status: "open"}, {ID: "new:next", Author: "claude", Summary: "New", Evidence: "file:9", Material: true, Status: "open"}}}
	ledger, err := mergeFindings(previous, a)
	if err != nil {
		t.Fatal(err)
	}
	if !ledger[0].Material || ledger[2].ID != "F5" || a.Findings[1].ID != "F5" || !reflect.DeepEqual(ledger[1], previous[1]) {
		t.Fatalf("lost identity/materiality: %#v", ledger)
	}
	unchanged, err := mergeFindings(ledger, &Assessment{})
	if err != nil || !reflect.DeepEqual(unchanged, ledger) {
		t.Fatalf("omission closed findings: %#v %v", unchanged, err)
	}
	_, err = mergeFindings(previous, &Assessment{Findings: []Finding{{ID: "C1", Author: "claude", Status: "resolved"}}})
	if err == nil {
		t.Fatal("Claude closed Codex's finding")
	}
	_, err = mergeFindings(previous, &Assessment{Findings: []Finding{{ID: "F9", Author: "claude", Status: "resolved"}}})
	if err == nil {
		t.Fatal("unknown prior finding accepted")
	}
}

func TestReviewThirdCallCanBecomeReadyAndReplayNeverLaunches(t *testing.T) {
	var calls atomic.Int32
	s, r := reviewFixture(t, reviewTestRunner(func(ctx context.Context, req runner.Request) (runner.Result, error) {
		calls.Add(1)
		return completeTestReview(ctx, req)
	}))
	for i := 1; i <= 3; i++ {
		if i > 1 {
			var err error
			r, err = s.edit(context.Background(), r.ID, func(record *Record) error {
				p := *current(*record)
				p.Number++
				p.ScopeReason = fmt.Sprintf("Independent re-review round %d with new evidence rationale", i)
				if err := s.sealCandidate(record, &p); err != nil {
					return err
				}
				record.Candidates = append(record.Candidates, p)
				record.Status = "draft"
				record.CodexEndorsed = ""
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		}
		in := ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: fmt.Sprintf("review-%d", i)}
		if _, err := s.Review(context.Background(), in); err != nil {
			t.Fatal(err)
		}
		r = awaitReview(t, s, r.ID)
		if r.Used != i || r.Attempts[i-1].Status != "reviewed" {
			t.Fatalf("ledger = %#v", r.Attempts)
		}
		if _, err := s.Review(context.Background(), in); err != nil {
			t.Fatalf("duplicate delivery: %v", err)
		}
		if _, err := s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: fmt.Sprintf("duplicate-%d", i)}); err == nil {
			t.Fatal("same input replayed with new token")
		}
	}
	r, err := s.Reconcile(context.Background(), ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reconcile", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "All required checks and both independent reviews pass."})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "ready" || r.Used != 3 || calls.Load() != 3 || r.FinalArtifact == "" {
		t.Fatalf("third-call outcome: status=%s used=%d calls=%d blockers=%v", r.Status, r.Used, calls.Load(), r.Blockers)
	}
}

func TestReviewLaunchAccountingAndFailureRequireContinuation(t *testing.T) {
	for _, state := range []string{runner.LaunchNotStarted, runner.LaunchStarted, ""} {
		t.Run(state, func(t *testing.T) {
			s, r := reviewFixture(t, reviewTestRunner(func(context.Context, runner.Request) (runner.Result, error) {
				return runner.Result{LaunchState: state}, errors.New("provider unavailable")
			}))
			_, err := s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"})
			if err != nil {
				t.Fatal(err)
			}
			r = awaitReview(t, s, r.ID)
			want := 1
			if state == runner.LaunchNotStarted {
				want = 0
			}
			if r.Used != want || r.Control != "failed" {
				t.Fatalf("accounting status=%s used=%d", r.Control, r.Used)
			}
			if state == "" && r.Uncertain != 1 {
				t.Fatal("uncertain launch reservation was lost")
			}
			if _, err = s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "retry"}); err == nil {
				t.Fatal("failure automatically retried")
			}
		})
	}
}

func TestReviewPreflightAndTamperNeverEndorse(t *testing.T) {
	for _, which := range []string{"rubric", "bundle", "unknown coverage"} {
		t.Run(which, func(t *testing.T) {
			var calls atomic.Int32
			s, r := reviewFixture(t, reviewTestRunner(func(ctx context.Context, req runner.Request) (runner.Result, error) {
				calls.Add(1)
				return completeTestReview(ctx, req)
			}))
			switch which {
			case "rubric":
				if err := os.WriteFile(r.SkillArtifact, []byte("tampered"), 0600); err != nil {
					t.Fatal(err)
				}
			case "bundle":
				path := filepath.Join(current(r).Bundle.Path, "source", "feature.go")
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte("tampered"), 0600); err != nil {
					t.Fatal(err)
				}
			default:
				var err error
				r, err = s.edit(context.Background(), r.ID, func(record *Record) error {
					current(*record).Coverage = []Coverage{{Path: "feature.go", Kind: "unknown"}}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"}); err == nil {
				t.Fatal("invalid evidence launched review")
			}
			latest, err := s.load(context.Background(), r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if calls.Load() != 0 || len(latest.Attempts) != 0 {
				t.Fatal("preflight spent allowance")
			}
		})
	}
}

func TestReviewCanceledBeforeLaunchRetainsAttemptStatus(t *testing.T) {
	ctx, done := context.WithTimeout(context.Background(), 5*time.Second)
	defer done()
	atLaunch, proceed := make(chan struct{}), make(chan struct{})
	var starts atomic.Int32
	s, r := reviewFixture(t, reviewTestRunner(func(_ context.Context, req runner.Request) (runner.Result, error) {
		close(atLaunch)
		select {
		case <-proceed:
		case <-ctx.Done():
			return runner.Result{LaunchState: runner.LaunchNotStarted}, ctx.Err()
		}
		release, err := req.BeforeStart()
		if err != nil {
			return runner.Result{LaunchState: runner.LaunchNotStarted}, err
		}
		release()
		starts.Add(1)
		return runner.Result{LaunchState: runner.LaunchStarted}, errors.New("unexpected launch")
	}))
	if _, err := s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-atLaunch:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if _, err := s.Cancel(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	close(proceed)
	r = awaitReview(t, s, r.ID)
	if r.Control != "canceled" || r.Attempts[0].Status != "canceled" || r.Attempts[0].LaunchState != runner.LaunchNotStarted || r.Used != 0 || starts.Load() != 0 {
		t.Fatalf("wrong history for a review canceled before launch: %+v", r)
	}
}

func TestReviewCancelCannotPromoteLateResult(t *testing.T) {
	started, release := make(chan struct{}), make(chan struct{})
	s, r := reviewFixture(t, reviewTestRunner(func(ctx context.Context, req runner.Request) (runner.Result, error) {
		result, err := completeTestReview(ctx, req)
		close(started)
		<-release
		return result, err
	}))
	if _, err := s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"}); err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("review did not launch")
	}
	if _, err := s.Cancel(context.Background(), r.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	r = awaitReview(t, s, r.ID)
	if r.Control != "canceled" || r.Status == "ready" || r.Used != 1 || r.CodexEndorsed != "" {
		t.Fatalf("late review promoted: %#v", r)
	}
}

func TestReviewCanceledLateFindingsSurviveContinuation(t *testing.T) {
	ctx := context.Background()
	s, r := reviewFixture(t, reviewTestRunner(completeTestReview))
	var err error
	r, err = s.edit(ctx, r.ID, func(record *Record) error {
		record.Control = "running"
		record.Attempts = []Attempt{{Number: 1, RequestID: "review", InputHash: current(*record).InputHash, Status: "running", LaunchState: "started"}}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Cancel(ctx, r.ID); err != nil {
		t.Fatal(err)
	}
	// Deterministically model cancellation after output was successfully
	// verified/parsed, immediately before finish persists the completed result.
	s.finish(r.ID, 1, runner.Result{LaunchState: runner.LaunchStarted, Completed: true}, &Assessment{
		InputHash: current(r).InputHash, Report: "Material issue remains despite contradictory endorsement.", Endorsed: true,
		Findings: []Finding{{ID: "new:late", Author: "claude", Summary: "Late material issue", Evidence: "feature.go:1", Material: true, Status: "open"}},
	}, nil)
	r, err = s.load(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Control != "canceled" || r.Attempts[0].Status != "reviewed" || !r.Attempts[0].Review.Endorsed || len(r.Findings) != 1 || r.Findings[0].ID != "F1" || r.Findings[0].Status != "open" {
		t.Fatalf("late evidence/stop state not retained: control=%s attempts=%#v findings=%#v", r.Control, r.Attempts, r.Findings)
	}
	r, err = s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "continue", UserInstruction: "Resume with the retained review evidence."})
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reconcile", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "Reconcile the completed exact-input review."})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status == "ready" || len(r.Findings) != 1 || r.Findings[0].Status != "open" {
		t.Fatal("continuation discarded the late material finding")
	}
	// Existing affected records may already have a completed attempt without
	// its ledger entry. The attempt's own finding still prevents readiness.
	r, err = s.edit(ctx, r.ID, func(record *Record) error { record.Findings = nil; return nil })
	if err != nil {
		t.Fatal(err)
	}
	r, err = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reconcile-historical", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "Inspect retained assessment independently of the ledger."})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status == "ready" || !strings.Contains(strings.Join(r.Blockers, ";"), "exact review retains unresolved material finding F1") {
		t.Fatal("retained assessment's material issue did not block readiness")
	}
}

func TestReviewLateOlderCandidateCannotCloseCurrentIssue(t *testing.T) {
	prior := []Finding{{ID: "F1", Author: "claude", Summary: "Current material issue", Evidence: "feature.go:1", Material: true, Status: "open"}, {ID: "C1", Author: "codex", Summary: "Independent objection", Evidence: "feature.go:2", Material: true, Status: "open"}}
	a := &Assessment{Findings: []Finding{{ID: "F1", Author: "claude", Summary: "Old candidate fixed it", Evidence: "older candidate feature.go:1", Material: true, Status: "resolved"}, {ID: "new:old-review", Author: "claude", Summary: "Additional issue", Evidence: "feature.go:3", Material: true, Status: "open"}}}
	ledger, err := mergeRetainedFindings(prior, a, false)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ledger[:2], prior) || ledger[2].ID != "F2" || ledger[2].Status != "open" {
		t.Fatalf("late review closed/lost a current objection: %#v", ledger)
	}
}

func TestReviewFixedClaimStillNeedsExplicitClaudeResolution(t *testing.T) {
	ctx := context.Background()
	s, r := reviewFixture(t, reviewTestRunner(completeTestReview))
	var err error
	r, err = s.edit(ctx, r.ID, func(record *Record) error {
		record.Findings = []Finding{{ID: "F1", Author: "claude", Summary: "Material issue", Evidence: "feature.go:1", Material: true, Status: "open"}}
		record.Responses = []Response{{FindingID: "F1", Disposition: "fixed", Rationale: "Codex claims this is fixed; Claude must verify.", Material: true}}
		candidate := current(*record)
		candidate.Findings = append([]Finding(nil), record.Findings...)
		candidate.Responses = append([]Response(nil), record.Responses...)
		return s.sealCandidate(record, candidate)
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review-fixed-claim"}); err != nil {
		t.Fatal(err)
	}
	r = awaitReview(t, s, r.ID)
	r, err = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reconcile-fixed-claim", InputHash: current(r).InputHash, Responses: current(r).Responses, CodexEndorsed: true, Summary: "Claude omitted the prior issue rather than explicitly verifying its resolution."})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status == "ready" || len(r.Findings) != 1 || r.Findings[0].Status != "open" {
		t.Fatal("claimed fixed plus omission improperly closed the finding")
	}
}

func TestReviewCompletionRechecksBundleAndLiveSource(t *testing.T) {
	for _, which := range []string{"bundle", "live source"} {
		t.Run(which, func(t *testing.T) {
			started, release := make(chan struct{}), make(chan struct{})
			s, r := reviewFixture(t, reviewTestRunner(func(ctx context.Context, req runner.Request) (runner.Result, error) {
				result, err := completeTestReview(ctx, req)
				close(started)
				<-release
				return result, err
			}))
			if _, err := s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"}); err != nil {
				t.Fatal(err)
			}
			select {
			case <-started:
			case <-time.After(3 * time.Second):
				t.Fatal("review did not launch")
			}
			path := filepath.Join(r.RepositoryPath, "feature.go")
			if which == "bundle" {
				path = filepath.Join(current(r).Bundle.Path, "source", "feature.go")
				if err := os.Chmod(path, 0600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(path, []byte("changed during review"), 0600); err != nil {
				t.Fatal(err)
			}
			close(release)
			r = awaitReview(t, s, r.ID)
			if r.Status == "ready" || r.Used != 1 {
				t.Fatalf("changed evidence promoted: %s used=%d", r.Status, r.Used)
			}
			if which == "bundle" && r.Control != "failed" {
				t.Fatal("bundle corruption did not fail review")
			}
			if which == "live source" && (r.Attempts[0].Review == nil || r.Error == "") {
				t.Fatal("old-candidate evidence or stale-source warning lost")
			}
		})
	}
}

func TestReviewOutputRedactsRecognizedCredentials(t *testing.T) {
	a, err := parseAssessment(`{"input_hash":"exact","report":"password=supersecretpassword","endorsed":false,"findings":[{"id":"new:x","summary":"token ghp_12345678901234567890","evidence":"api_key=abcdefghijklmnop","material":true,"status":"open"}]}`, "exact")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(a)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"supersecretpassword", "ghp_12345678901234567890", "abcdefghijklmnop"} {
		if strings.Contains(string(b), secret) {
			t.Fatal("credential retained")
		}
	}
}

func TestReconcileIncompleteHandoffAndExactResponseBinding(t *testing.T) {
	for _, mode := range []string{"new response", "stale source", "no review", "codex finding", "missing check", "override", "tampered review"} {
		t.Run(mode, func(t *testing.T) {
			s, r := reviewFixture(t, reviewTestRunner(completeTestReview))
			if mode != "no review" {
				if _, err := s.Review(context.Background(), ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"}); err != nil {
					t.Fatal(err)
				}
				r = awaitReview(t, s, r.ID)
			}
			in := ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reconcile", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "Retained evidence and unresolved work."}
			switch mode {
			case "new response", "codex finding":
				var err error
				r, err = s.edit(context.Background(), r.ID, func(record *Record) error {
					record.Findings = []Finding{{ID: "C1", Author: "codex", Material: true, Status: "open", Summary: "Concern", Evidence: "source:1"}}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
				in.ExpectedRevision = r.Revision
				if mode == "new response" {
					in.Responses = []Response{{FindingID: "C1", Disposition: "fixed", Rationale: "Claimed fix needs review", Material: true}}
				}
			case "stale source":
				if err := os.WriteFile(filepath.Join(r.RepositoryPath, "feature.go"), []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing check":
				var err error
				r, err = s.edit(context.Background(), r.ID, func(record *Record) error { record.Operations = nil; return nil })
				if err != nil {
					t.Fatal(err)
				}
				in.ExpectedRevision = r.Revision
			case "override":
				in.UserOverride = "Return this as a human exception."
				in.CodexEndorsed = false
			case "tampered review":
				if err := os.WriteFile(r.Attempts[0].Artifact, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			r, err := s.Reconcile(context.Background(), in)
			if err != nil {
				t.Fatal(err)
			}
			if r.Status == "ready" || r.FinalArtifact == "" {
				t.Fatalf("incomplete handoff failed: %s %v", r.Status, r.Blockers)
			}
			if mode == "override" && !strings.Contains(r.Summary, "not agent agreement") {
				t.Fatal("override mislabeled")
			}
		})
	}
}

func TestReviewPromptExcludesSelfVerdictAndUsesBundle(t *testing.T) {
	s, r := reviewFixture(t, reviewTestRunner(completeTestReview))
	r.Summary = "UNREVIEWED_SELF_VERDICT"
	r.CodexEndorsed = "UNREVIEWED_ENDORSEMENT"
	prompt, err := s.prompt(r)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(prompt, r.Summary) || strings.Contains(prompt, r.CodexEndorsed) || !strings.Contains(prompt, "Complete original ticket") {
		t.Fatal("prompt lost independent first-pass evidence")
	}
}
