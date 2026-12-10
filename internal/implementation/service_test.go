package implementation

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"developeragent/internal/planning"
	"developeragent/internal/workspace"
)

type contractFixture struct {
	contract planning.Contract
	revoked  bool
}

func (p *contractFixture) ImplementationContract(context.Context, string) (planning.Contract, error) {
	if p.revoked {
		return planning.Contract{}, errors.New("revoked")
	}
	return p.contract, nil
}
func (p *contractFixture) ValidateImplementationContract(_ context.Context, c planning.Contract) error {
	if p.revoked || hash(c) != hash(p.contract) {
		return errors.New("contract changed")
	}
	return nil
}
func writableCleanup(t *testing.T, root string) {
	t.Helper()
	t.Cleanup(func() {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
			if e == nil && d.IsDir() {
				return os.Chmod(p, 0700)
			}
			return e
		})
	})
}
func coreFixture(t *testing.T) (*Service, Record, *contractFixture) {
	t.Helper()
	ctx := context.Background()
	source := t.TempDir()
	source, _ = canonical(source)
	data := t.TempDir()
	writableCleanup(t, data)
	if e := os.WriteFile(filepath.Join(source, "main.txt"), []byte("user baseline\n"), 0600); e != nil {
		t.Fatal(e)
	}
	snap, e := workspace.New(data).RequirementsSnapshot(ctx, source)
	if e != nil {
		t.Fatal(e)
	}
	p := &contractFixture{contract: planning.Contract{PlanID: "plan-one", RequirementsRoot: "root-one", RepositoryPath: source, Requirements: planning.RequirementRef{ID: "req-one", Report: "R1 preserve baseline, implement feature", Context: "Full original ticket"}, Plan: planning.PlanVersion{InputHash: "exact-plan", Text: "Implement feature and verify R1"}, Snapshot: snap, Generation: 1}}
	s, e := Open(data, reviewTestRunner(completeTestReview), p)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = s.Close() })
	checks := []CheckSpec{{ID: "unit", Required: true, Requirements: []string{"R1"}, PlanReference: "verification", Method: "inspect exact output", Assumptions: "All inputs are captured source", InputScope: "source"}, {ID: "edge", Required: true, Requirements: []string{"R1"}, PlanReference: "verification", Method: "inspect boundary", Assumptions: "All inputs are captured source", InputScope: "source"}}
	r, e := s.Begin(ctx, BeginInput{RequirementsID: "req-one", PlanID: "plan-one", InputHash: "exact-plan", RequestID: "begin", UserInstruction: "Ok implement the plan", Checks: checks})
	if e != nil {
		t.Fatal(e)
	}
	return s, r, p
}
func fixtureUpdate(t *testing.T, s *Service, r Record, classes []Classification) Record {
	t.Helper()
	v, e := s.Update(context.Background(), UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: fmt.Sprintf("update-%d", r.Revision), ScopeReason: "Changes implement the approved feature; original user bytes preserved.", Classifications: classes})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func fixtureIntent(t *testing.T, s *Service, r Record, kind, id, cycle string, files map[string]string) Record {
	t.Helper()
	v, e := s.Intent(context.Background(), IntentInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: fmt.Sprintf("intent-%d", r.Revision), Owner: "conversation", Kind: kind, CheckID: id, CycleID: cycle, SourceHash: observed(r).Hash, ExpectedFiles: files, Rationale: "Approved implementation and acceptance evidence"})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func fixtureCheck(t *testing.T, s *Service, r Record, id, status, cycle string) Record {
	t.Helper()
	r = fixtureIntent(t, s, r, "check", id, cycle, nil)
	op := r.Operations[len(r.Operations)-1]
	spec, _ := checkSpec(r, id)
	v, e := s.RecordOperation(context.Background(), RecordInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: fmt.Sprintf("record-%d", r.Revision), Owner: op.Owner, OperationID: op.ID, Status: status, ToolReference: "native/test-session", Method: spec.Method, Output: "Observed actual acceptance behavior", Assumptions: "Captured source is the entire input"})
	if e != nil {
		t.Fatal(e)
	}
	return v
}
func fixtureFinish(t *testing.T, s *Service, r Record, id string) Record {
	t.Helper()
	v, e := s.RecordOperation(context.Background(), RecordInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: fmt.Sprintf("finish-%d", r.Revision), Owner: "conversation", OperationID: id})
	if e != nil {
		t.Fatal(e)
	}
	return v
}

func TestLargeCandidateKeepsDiffInSealedBundle(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	const path = "large.txt"
	r = fixtureIntent(t, s, r, "edit", "", "", map[string]string{path: "absent"})
	op := r.Operations[len(r.Operations)-1]
	content := strings.Repeat("new source evidence\n", inlineDiffLimit/16)
	if err := os.WriteFile(filepath.Join(r.RepositoryPath, path), []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.RecordOperation(ctx, RecordInput{
		ID: r.ID, ExpectedRevision: r.Revision, RequestID: "record-large-edit",
		Owner: op.Owner, OperationID: op.ID, Status: "passed", ToolReference: "native/editor",
		ExpectedFiles: map[string]string{path: digest(content) + ":false"},
		Output:        "Added source evidence",
	})
	if err != nil {
		t.Fatal(err)
	}
	r = fixtureUpdate(t, s, r, nil)
	p := current(r)
	if p.Diff != "" || p.DiffFile != candidateDiffFile {
		t.Fatal("large diff must be referenced by the candidate")
	}
	if err := s.verifyCandidate(r, *p); err != nil {
		t.Fatal(err)
	}
	docs, err := ConsultationCandidateDocuments(ctx, *p)
	if err != nil {
		t.Fatal(err)
	}
	diff := docs["changes.diff"]
	if len(diff) <= inlineDiffLimit || !strings.Contains(string(diff), "+new source evidence") {
		t.Fatal("consultation did not retrieve the complete sealed diff")
	}
	prompt, err := s.prompt(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(prompt, "evidence-map.md") || strings.Contains(prompt, r.Contract.Requirements.Context) {
		t.Fatal("prompt should reference the sealed context")
	}
	contract, err := os.ReadFile(filepath.Join(p.Bundle.Path, "contract.json"))
	if err != nil || !strings.Contains(string(contract), r.Contract.Requirements.Context) {
		t.Fatalf("sealed contract must retain the full ticket: %v", err)
	}
}

func TestCoreNoIntentAndLaterSamePathAreUnknown(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	manifest, e := workspace.SnapshotManifest(ctx, r.Baseline)
	if e != nil {
		t.Fatal(e)
	}
	r = fixtureIntent(t, s, r, "edit", "", "", map[string]string{"main.txt": manifest["main.txt"]})
	op := r.Operations[len(r.Operations)-1]
	if e = os.WriteFile(filepath.Join(r.RepositoryPath, "main.txt"), []byte("implemented\n"), 0600); e != nil {
		t.Fatal(e)
	}
	snap, e := s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
	if e != nil {
		t.Fatal(e)
	}
	post, e := workspace.SnapshotManifest(ctx, snap)
	if e != nil {
		t.Fatal(e)
	}
	_ = workspace.RemoveSnapshot(snap.Path)
	r, e = s.RecordOperation(ctx, RecordInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "record-edit", Owner: op.Owner, OperationID: op.ID, Status: "passed", ExpectedFiles: map[string]string{"main.txt": post["main.txt"]}, ToolReference: "native/editor", Output: "Edit completed"})
	if e != nil {
		t.Fatal(e)
	}
	if e = os.WriteFile(filepath.Join(r.RepositoryPath, "main.txt"), []byte("unexpected later edit\n"), 0600); e != nil {
		t.Fatal(e)
	}
	r = fixtureUpdate(t, s, r, nil)
	c := current(r)
	if len(c.Coverage) != 2 || c.Coverage[0].Kind != "task" || c.Coverage[1].Kind != "unknown" {
		t.Fatalf("coverage=%#v", c.Coverage)
	}
	if _, e = s.Intent(ctx, IntentInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "blocked", Owner: "conversation", Kind: "check", CheckID: "unit", SourceHash: c.Snapshot.Hash, Rationale: "Verify"}); e == nil {
		t.Fatal("unknown ownership permitted native work")
	}
	cl := c.Coverage[1]
	r = fixtureUpdate(t, s, r, []Classification{{TransitionID: cl.TransitionID, Path: cl.Path, Before: cl.Before, After: cl.After, Kind: "user", Rationale: "User confirmed this in-scope edit", UserInstruction: "Keep the later edit"}})
	if e = verifyCoverage(ctx, r); e != nil {
		t.Fatal(e)
	}
	r = fixtureCheck(t, s, r, "unit", "passed", "")
	r = fixtureCheck(t, s, r, "edge", "passed", "")
	r = fixtureUpdate(t, s, r, nil)
	if e = s.fresh(ctx, r); e != nil {
		t.Fatal(e)
	}
	if len(current(r).Coverage) != 2 || current(r).Coverage[1].Kind != "user" {
		t.Fatal("manual attribution lost")
	}
	b, e := os.ReadFile(filepath.Join(r.Baseline.Path, "main.txt"))
	if e != nil || string(b) != "user baseline\n" {
		t.Fatal("baseline overwritten")
	}
	_, e = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"})
	if e != nil {
		t.Fatal(e)
	}
	r = awaitReview(t, s, r.ID)
	r, e = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "finish", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "Verified exact native candidate and checks"})
	if e != nil || r.Status != "ready" {
		t.Fatalf("handoff=%s %v blockers=%v", r.Status, e, r.Blockers)
	}
}
func TestCoreCompleteDeltaIncludesDeleteAddModeAndGeneratedOutput(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	r = fixtureIntent(t, s, r, "check", "unit", "", nil)
	op := r.Operations[len(r.Operations)-1]
	if e := os.Remove(filepath.Join(r.RepositoryPath, "main.txt")); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(r.RepositoryPath, "new.bin"), []byte{0, 1, 2}, 0700); e != nil {
		t.Fatal(e)
	}
	spec, _ := checkSpec(r, "unit")
	r, e := s.RecordOperation(ctx, RecordInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "generated", Owner: op.Owner, OperationID: op.ID, Status: "passed", ToolReference: "native/check", Method: spec.Method, Output: "Command generated output", Assumptions: "Unexpected output"})
	if e != nil {
		t.Fatal(e)
	}
	r = fixtureUpdate(t, s, r, nil)
	if len(current(r).Coverage) != 2 {
		t.Fatal("incomplete delta")
	}
	for _, c := range current(r).Coverage {
		if c.Kind != "unknown" {
			t.Fatal("unplanned check output became task work")
		}
	}
	if !strings.Contains(current(r).Diff, "Binary change") {
		t.Fatal("binary change omitted")
	}
	if len(s.checkBlockers(ctx, r)) == 0 {
		t.Fatal("mutating check accepted")
	}
}
func TestCoreRepairAllowanceCannotResetWithSubsetOrDifferentFailure(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	r = fixtureCheck(t, s, r, "unit", "failed", "")
	if r.FailedCycles != 0 || !r.FailureEpisode {
		t.Fatal("initial failure spent repair allowance")
	}
	for n := 0; n < 3; n++ {
		r = fixtureIntent(t, s, r, "repair_cycle", "", "", nil)
		cycle := r.Cycles[len(r.Cycles)-1].ID
		r = fixtureCheck(t, s, r, "unit", "passed", cycle)
		if n == 1 {
			r = fixtureCheck(t, s, r, "edge", "failed", cycle)
		}
		r = fixtureFinish(t, s, r, cycle)
		if r.FailedCycles != n+1 || !r.FailureEpisode {
			t.Fatal("subset/different failure reset counter")
		}
	}
	_, e := s.Intent(ctx, IntentInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "fourth", Owner: "conversation", Kind: "repair_cycle", SourceHash: observed(r).Hash, Rationale: "Try again"})
	if e == nil {
		t.Fatal("fourth repair allowed")
	}
	grant := ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "grant", UserInstruction: "Allow one additional repair", AdditionalRepairs: 1}
	r, e = s.Continue(ctx, grant)
	if e != nil {
		t.Fatal(e)
	}
	replay, e := s.Continue(ctx, grant)
	if e != nil || replay.RepairLimit != 4 {
		t.Fatal("grant duplicated")
	}
	r = fixtureIntent(t, s, r, "repair_cycle", "", "", nil)
	cycle := r.Cycles[len(r.Cycles)-1].ID
	r = fixtureCheck(t, s, r, "unit", "passed", cycle)
	r = fixtureCheck(t, s, r, "edge", "passed", cycle)
	r = fixtureFinish(t, s, r, cycle)
	if r.FailureEpisode || r.FailedCycles != 0 {
		t.Fatal("all-set success failed to close episode")
	}
}
func TestCoreUnavailableStopsAndCancelRetainsNativeOwnership(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	r = fixtureCheck(t, s, r, "unit", "unavailable", "")
	_, e := s.Intent(ctx, IntentInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "repair", Owner: "conversation", Kind: "repair_cycle", SourceHash: observed(r).Hash, Rationale: "Try anyway"})
	if e == nil {
		t.Fatal("unavailable prerequisite did not stop")
	}
	r, e = s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "continue", UserInstruction: "Prerequisite resolved; resume checks"})
	if e != nil {
		t.Fatal(e)
	}
	r = fixtureIntent(t, s, r, "repair_cycle", "", "", nil)
	cycle := r.Cycles[len(r.Cycles)-1].ID
	r = fixtureIntent(t, s, r, "check", "unit", cycle, nil)
	op := r.Operations[len(r.Operations)-1]
	r, e = s.Cancel(ctx, r.ID)
	if e != nil {
		t.Fatal(e)
	}
	if owner, _ := nativeOwner(r); owner != "conversation" {
		t.Fatal("cancel pretended native process stopped")
	}
	_, e = s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "unsafe-resume", UserInstruction: "Resume"})
	if e == nil {
		t.Fatal("uncertain native ownership silently cleared")
	}
	spec, _ := checkSpec(r, "unit")
	r, e = s.RecordOperation(ctx, RecordInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "late", Owner: op.Owner, OperationID: op.ID, Status: "canceled", ToolReference: "native/tool-session", Method: spec.Method, Output: "Canceled via native tool", Assumptions: "No result", NativeCancellation: "observed stopped"})
	if e != nil || r.Control != "canceled" {
		t.Fatal("late record resumed stopped stage")
	}
}
func TestCoreRebindRetainsHistoryAndInvalidatesChecks(t *testing.T) {
	s, r, p := coreFixture(t)
	ctx := context.Background()
	r = fixtureCheck(t, s, r, "unit", "passed", "")
	r = fixtureCheck(t, s, r, "edge", "passed", "")
	r = fixtureUpdate(t, s, r, nil)
	old := current(r).InputHash
	baseline := r.Baseline.Hash
	r, e := s.Cancel(ctx, r.ID)
	if e != nil {
		t.Fatal(e)
	}
	p.contract.Generation++
	p.contract.Plan.InputHash = "new-agreed"
	r, e = s.Rebind(ctx, RebindInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "rebind", PlanID: p.contract.PlanID, RequirementsID: p.contract.Requirements.ID, InputHash: p.contract.Plan.InputHash, UserInstruction: "Use newly agreed plan", Checks: r.Checks})
	if e != nil {
		t.Fatal(e)
	}
	if r.Control != "canceled" || r.Baseline.Hash != baseline || len(r.Operations) != 2 || len(r.Epochs) != 2 {
		t.Fatal("rebind reset history or control")
	}
	if e = s.fresh(ctx, r); e == nil {
		t.Fatal("old candidate reused after rebind")
	}
	r, e = s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "resume", UserInstruction: "Resume implementation"})
	if e != nil {
		t.Fatal(e)
	}
	r = fixtureUpdate(t, s, r, nil)
	if current(r).InputHash == old || len(checkEvidence(r)) != 0 {
		t.Fatal("new contract reused old checks/input")
	}
}
func TestCoreDuplicateBeginAfterSourceEditAndRevisionConflict(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	if e := os.WriteFile(filepath.Join(r.RepositoryPath, "main.txt"), []byte("changed"), 0600); e != nil {
		t.Fatal(e)
	}
	duplicate, e := s.Begin(ctx, BeginInput{RequirementsID: "req-one", PlanID: "plan-one", InputHash: "exact-plan", RequestID: "begin", UserInstruction: "Ok implement the plan", Checks: r.Checks})
	if e != nil || duplicate.ID != r.ID {
		t.Fatal("duplicate begin failed after implementation edits")
	}
	_, e = s.Update(ctx, UpdateInput{ID: r.ID, ExpectedRevision: 0, RequestID: "stale", ScopeReason: "approved"})
	if !errors.Is(e, ErrConflict) {
		t.Fatal("stale revision accepted")
	}
}

func TestCoreCycleCannotResetAfterUnobservedEdit(t *testing.T) {
	s, r, _ := coreFixture(t)
	r = fixtureCheck(t, s, r, "unit", "failed", "")
	r = fixtureIntent(t, s, r, "repair_cycle", "", "", nil)
	id := r.Cycles[len(r.Cycles)-1].ID
	r = fixtureCheck(t, s, r, "unit", "passed", id)
	r = fixtureCheck(t, s, r, "edge", "passed", id)
	if e := os.WriteFile(filepath.Join(r.RepositoryPath, "main.txt"), []byte("changed after checks"), 0600); e != nil {
		t.Fatal(e)
	}
	r = fixtureFinish(t, s, r, id)
	if !r.FailureEpisode || r.FailedCycles != 1 || r.Cycles[len(r.Cycles)-1].Status != "failed" {
		t.Fatal("unobserved edits reset failed repair episode")
	}
}

func TestCoreNativeClaimSurvivesNewClientAndOtherStage(t *testing.T) {
	s, r, p := coreFixture(t)
	ctx := context.Background()
	r = fixtureIntent(t, s, r, "check", "unit", "", nil)
	otherPlan := &contractFixture{contract: p.contract}
	otherPlan.contract.RequirementsRoot = "another-root"
	otherPlan.contract.PlanID = "another-plan"
	other, e := Open(s.data, reviewTestRunner(completeTestReview), otherPlan)
	if e != nil {
		t.Fatal(e)
	}
	defer other.Close()
	second, e := other.Begin(ctx, BeginInput{RequirementsID: "req-one", PlanID: "another-plan", InputHash: "exact-plan", RequestID: "another-begin", UserInstruction: "Implement same project", Checks: r.Checks})
	if e != nil {
		t.Fatal(e)
	}
	_, e = other.Intent(ctx, IntentInput{ID: second.ID, ExpectedRevision: second.Revision, RequestID: "conflicting", Owner: "second-conversation", Kind: "check", CheckID: "unit", SourceHash: second.Baseline.Hash, Rationale: "Check"})
	if e == nil {
		t.Fatal("second stage stole project ownership")
	}
	loaded, e := other.Status(ctx, r.ID)
	if e != nil {
		t.Fatal(e)
	}
	if len(loaded.Operations) != 1 || loaded.Operations[0].Status != "running" {
		t.Fatal("new client lost reservation")
	}
}

func TestCoreRecordedCanonicalAndRedactedEvidenceReplays(t *testing.T) {
	s, r, _ := coreFixture(t)
	ctx := context.Background()
	r = fixtureIntent(t, s, r, "check", "unit", "", nil)
	op := r.Operations[len(r.Operations)-1]
	spec, _ := checkSpec(r, "unit")
	in := RecordInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "redacted", Owner: op.Owner, OperationID: op.ID, Status: "passed", ToolReference: "native/session", Method: spec.Method, Output: "password=supersecretpassword", Assumptions: "Source only"}
	first, e := s.RecordOperation(ctx, in)
	if e != nil {
		t.Fatal(e)
	}
	second, e := s.RecordOperation(ctx, in)
	if e != nil || second.Revision != first.Revision {
		t.Fatalf("original input failed replay: %v", e)
	}
	if strings.Contains(second.Operations[0].Evidence.Output, "supersecretpassword") {
		t.Fatal("secret retained")
	}
}

func TestCoreSameContractCannotWeakenChecks(t *testing.T) {
	s, r, p := coreFixture(t)
	_, e := s.Rebind(context.Background(), RebindInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "weaken", PlanID: p.contract.PlanID, RequirementsID: p.contract.Requirements.ID, InputHash: p.contract.Plan.InputHash, UserInstruction: "Continue", Checks: r.Checks[:1]})
	if e == nil {
		t.Fatal("same contract discarded required check")
	}
}

func TestCoreRepairCycleCannotHideRepeatedDiagnostics(t *testing.T) {
	s, r, _ := coreFixture(t)
	r = fixtureCheck(t, s, r, "unit", "failed", "")
	r = fixtureIntent(t, s, r, "repair_cycle", "", "", nil)
	id := r.Cycles[len(r.Cycles)-1].ID
	r = fixtureCheck(t, s, r, "unit", "failed", id)
	for _, kind := range []string{"check", "edit"} {
		_, e := s.Intent(context.Background(), IntentInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "repeat-" + kind, Owner: "conversation", Kind: kind, CheckID: "unit", CycleID: id, SourceHash: observed(r).Hash, Rationale: "Retry"})
		if e == nil {
			t.Fatal("one cycle hid repeated repair/diagnostic execution")
		}
	}
	r = fixtureFinish(t, s, r, id)
	if r.FailedCycles != 1 {
		t.Fatal("failed cycle was not consumed")
	}
}

func TestCoreInformationalLimitationsReachReviewerAndHandoff(t *testing.T) {
	for _, blocking := range []bool{false, true} {
		t.Run(fmt.Sprint(blocking), func(t *testing.T) {
			s, r, _ := coreFixture(t)
			ctx := context.Background()
			r = fixtureCheck(t, s, r, "unit", "passed", "")
			r = fixtureCheck(t, s, r, "edge", "passed", "")
			in := UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "limitations", ScopeReason: "Approved feature", Limitations: []string{"No Git history is available; complete ordinary-folder baseline is captured."}, Classifications: []Classification{}, Responses: []Response{}}
			if blocking {
				in.BlockingLimitations = []string{"A required source file is unavailable; requirement coverage cannot be established."}
			}
			var e error
			r, e = s.Update(ctx, in)
			if e != nil {
				t.Fatal(e)
			}
			prompt, e := s.prompt(r)
			if e != nil || !strings.Contains(prompt, "review-context.json") {
				t.Fatalf("reviewer was not directed to the sealed disclosures: %v", e)
			}
			disclosures, e := os.ReadFile(filepath.Join(current(r).Bundle.Path, "review-context.json"))
			if e != nil || !strings.Contains(string(disclosures), in.Limitations[0]) {
				t.Fatalf("sealed reviewer input lost informational disclosure: %v", e)
			}
			_, e = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review"})
			if blocking {
				if e == nil {
					t.Fatal("material missing source launched review")
				}
				if len(r.Attempts) != 0 {
					t.Fatal("blocked review spent allowance")
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			r = awaitReview(t, s, r.ID)
			r, e = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "result", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "Reviewed with disclosed lack of Git history"})
			if e != nil || r.Status != "ready" {
				t.Fatalf("informational limitation prevented ready: %v %v", e, r.Blockers)
			}
			body, e := os.ReadFile(r.FinalArtifact)
			if e != nil || !strings.Contains(string(body), in.Limitations[0]) {
				t.Fatal("handoff lost disclosure")
			}
		})
	}
}

func TestLeadFindingsAndEvidenceAcrossClients(t *testing.T) {
	s, r, _ := coreFixture(t)
	if r.OriginHost != "codex" {
		t.Fatal(r.OriginHost)
	}
	s.Host = "antigravity"
	r = fixtureCheck(t, s, r, r.Checks[0].ID, "passed", "")
	r = fixtureUpdate(t, s, r, nil)
	if r.Candidates[0].Author != "antigravity" || r.Operations[0].Author != "antigravity" || r.OriginHost != "codex" {
		t.Fatal("lost author on handover")
	}
	f := Finding{ID: "C1", Author: "codex", Summary: "Check the note.", Evidence: "note.txt", Status: "open"}
	if err := s.updateLeadFindings(&r, []Finding{f}); err == nil {
		t.Fatal("accepted an invented author")
	}
	f.Author = "antigravity"
	if err := s.updateLeadFindings(&r, []Finding{f}); err != nil {
		t.Fatal(err)
	}
	s.Host = "codex"
	f.Author = "codex"
	if err := s.updateLeadFindings(&r, []Finding{f}); err == nil {
		t.Fatal("changed an existing finding's author")
	}
	f.Author = "antigravity"
	orig := f.Summary
	f.Summary = "Replace the previous finding"
	if err := s.updateLeadFindings(&r, []Finding{f}); err == nil {
		t.Fatal("rewrote a different author's finding")
	}
	f.Summary = orig
	f.Status = "resolved"
	if err := s.updateLeadFindings(&r, []Finding{f}); err != nil || r.Findings[0].UpdatedBy != "codex" || r.Findings[0].Author != "antigravity" {
		t.Fatal("lost authorship when resolving a prior finding", err)
	}

}
