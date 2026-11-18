package planning

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

func agreedFixture(t *testing.T, contextOnly bool) (*testFixture, Record) {
	t.Helper()
	f := newFixture(t, testReviewer(func(_ context.Context, req runner.Request) (runner.Result, error) { return assessmentResult(req, true) }), contextOnly)
	r := beginPlan(t, f)
	r = reviewPlan(t, f.s, r, "review-1")
	return f, reconcilePlan(t, f.s, r, "reconcile-1", true, nil)
}
func pinContract(t *testing.T, f *testFixture, r Record) Contract {
	t.Helper()
	c, err := f.s.ImplementationContract(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
func driftPlan(t *testing.T, f *testFixture, r Record) Record {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.source, "feature.txt"), []byte("expected implementation change"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := f.s.Status(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "needs_review" || r.FreshnessReason != "source_drift" || r.CodexEndorsed != "" {
		t.Fatalf("not a typed source observation: %+v", r)
	}
	return r
}

func TestImplementationContractOperationMatrix(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name    string
		advance int64
		valid   bool
		mutate  func(*testing.T, *testFixture, Record) Record
	}{
		{"begin existing", 0, true, func(t *testing.T, f *testFixture, r Record) Record {
			v, e := f.s.Begin(ctx, BeginInput{RequirementsID: f.requirements.ID, RequestID: "begin"})
			if e != nil {
				t.Fatal(e)
			}
			return v
		}},
		{"update true noop and duplicate", 0, true, func(t *testing.T, f *testFixture, r Record) Record {
			in := UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "noop", Plan: testPlan}
			v, e := f.s.Update(ctx, in)
			if e != nil {
				t.Fatal(e)
			}
			again, e := f.s.Update(ctx, in)
			if e != nil || again.Revision != v.Revision {
				t.Fatalf("replay: %v", e)
			}
			return again
		}},
		{"update changed input", 1, false, func(t *testing.T, f *testFixture, r Record) Record {
			return updatePlan(t, f.s, r, "changed", testPlan+"\nNew detail.", nil)
		}},
		{"continue identical input and duplicate", 1, false, func(t *testing.T, f *testFixture, r Record) Record {
			in := ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reopen", UserInstruction: "Review this plan again."}
			v, e := f.s.Continue(ctx, in)
			if e != nil {
				t.Fatal(e)
			}
			again, e := f.s.Continue(ctx, in)
			if e != nil || again.Revision != v.Revision {
				t.Fatalf("replay: %v", e)
			}
			return again
		}},
		{"new review after explicit reopen", 2, false, func(t *testing.T, f *testFixture, r Record) Record {
			v, e := f.s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "reopen", UserInstruction: "Review this plan again."})
			if e != nil {
				t.Fatal(e)
			}
			return reviewPlan(t, f.s, v, "review-2")
		}},
		{"reconcile same input", 1, false, func(t *testing.T, f *testFixture, r Record) Record {
			return reconcilePlan(t, f.s, r, "reconcile-2", true, nil)
		}},
		{"reconcile duplicate", 0, true, func(t *testing.T, f *testFixture, r Record) Record {
			in := ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision - 1, RequestID: "reconcile-1", InputHash: currentHash(t, r), CodexEndorsed: true, Summary: "Current plan and recorded findings evaluated against requirements."}
			v, e := f.s.Reconcile(ctx, in)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}},
		{"cancel agreed noop", 0, true, func(t *testing.T, f *testFixture, r Record) Record {
			v, e := f.s.Cancel(ctx, r.ID)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}},
		{"cancel after source drift", 1, false, func(t *testing.T, f *testFixture, r Record) Record {
			r = driftPlan(t, f, r)
			v, e := f.s.Cancel(ctx, r.ID)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}},
		{"status unchanged", 0, true, func(t *testing.T, f *testFixture, r Record) Record {
			v, e := f.s.Status(ctx, r.ID)
			if e != nil {
				t.Fatal(e)
			}
			return v
		}},
		{"status source drift", 0, true, driftPlan},
		{"status requirements changed", 0, false, func(t *testing.T, f *testFixture, r Record) Record {
			req := f.requirements
			req.FinalAssessment += "\nNew scope."
			f.reader.put(req)
			v, e := f.s.Status(ctx, r.ID)
			if e != nil {
				t.Fatal(e)
			}
			if v.FreshnessReason != "requirements_changed" {
				t.Fatalf("reason=%s", v.FreshnessReason)
			}
			return v
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, r := agreedFixture(t, false)
			c := pinContract(t, f, r)
			v := tt.mutate(t, f, r)
			if v.ContractGeneration != c.Generation+tt.advance {
				t.Fatalf("generation=%d want %d", v.ContractGeneration, c.Generation+tt.advance)
			}
			err := f.s.ValidateImplementationContract(ctx, c)
			if (err == nil) != tt.valid {
				t.Fatalf("continuity valid=%t: %v", tt.valid, err)
			}
			if err = f.s.verifyContractEvents(ctx, v); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestUnrelatedObservationRequiresNewReconciliationAuthority(t *testing.T) {
	for _, observeFirst := range []bool{false, true} {
		t.Run(map[bool]string{false: "before_status", true: "after_status"}[observeFirst], func(t *testing.T) {
			f, r := agreedFixture(t, false)
			c := pinContract(t, f, r)
			if err := os.WriteFile(filepath.Join(f.source, "notes.md"), []byte("unrelated notes"), 0600); err != nil {
				t.Fatal(err)
			}
			if observeFirst {
				var err error
				r, err = f.s.Status(context.Background(), r.ID)
				if err != nil {
					t.Fatal(err)
				}
			}
			in := UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "unrelated", Plan: testPlan, UnrelatedChanges: []ChangeReason{{Path: "notes.md", Rationale: "Documentation only; no code or dependency effects."}}}
			r, err := f.s.Update(context.Background(), in)
			if err != nil {
				t.Fatal(err)
			}
			if r.ContractGeneration != c.Generation+1 || r.Status != "reviewed" || r.CodexEndorsed != "" || currentHash(t, r) != c.Plan.InputHash {
				t.Fatal("unrelated update carried stale authority or changed reviewed input")
			}
			if err = f.s.ValidateImplementationContract(context.Background(), c); err == nil {
				t.Fatal("old contract survived new applicability assertion")
			}
			if _, err = f.s.ImplementationContract(context.Background(), r.ID); err == nil {
				t.Fatal("unreconciled observation minted an entry contract")
			}
			r = reconcilePlan(t, f.s, r, "fresh-reconcile", true, nil)
			next := pinContract(t, f, r)
			if next.Generation != c.Generation+2 || next.Snapshot.Hash == c.Snapshot.Hash || next.Plan.Snapshot.Hash != c.Plan.Snapshot.Hash {
				t.Fatal("new proof did not distinguish accepted versus reviewed source")
			}
		})
	}
}

func TestContractProofAndClassificationFailClosed(t *testing.T) {
	tests := []struct {
		name    string
		corrupt func(*testing.T, *testFixture, Record, *Contract)
	}{
		{"forged generation", func(t *testing.T, f *testFixture, r Record, c *Contract) { c.Generation++ }},
		{"forged proof", func(t *testing.T, f *testFixture, r Record, c *Contract) { c.ProofHash = strings.Repeat("0", 64) }},
		{"forged source reason", func(t *testing.T, f *testFixture, r Record, c *Contract) {
			r.Status = "needs_review"
			r.CodexEndorsed = ""
			r.FreshnessReason = "source_drift"
			r.FreshnessPaths = []string{"feature.txt"}
			writeCurrent(t, f.s, r)
		}},
		{"unknown reason", func(t *testing.T, f *testFixture, r Record, c *Contract) {
			r = driftPlan(t, f, r)
			r.FreshnessReason = "unknown"
			writeCurrent(t, f.s, r)
		}},
		{"event reference", func(t *testing.T, f *testFixture, r Record, c *Contract) {
			r.ContractEvents[len(r.ContractEvents)-1].Hash = strings.Repeat("0", 64)
			writeCurrent(t, f.s, r)
		}},
		{"event artifact", func(t *testing.T, f *testFixture, r Record, c *Contract) {
			path := r.ContractEvents[0].Artifact
			if err := os.Chmod(path, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"rubric", func(t *testing.T, f *testFixture, r Record, c *Contract) {
			if err := os.Chmod(r.SkillArtifact, 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(r.SkillArtifact, []byte("changed"), 0600); err != nil {
				t.Fatal(err)
			}
		}},
		{"not actual reconcile", func(t *testing.T, f *testFixture, r Record, c *Contract) {
			v, err := f.s.Cancel(context.Background(), r.ID)
			if err != nil {
				t.Fatal(err)
			}
			proof, h, err := f.s.historyRecord(context.Background(), r.ID, v.Revision)
			if err != nil {
				t.Fatal(err)
			}
			*c = contractFromRecord(proof, h)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, r := agreedFixture(t, false)
			c := pinContract(t, f, r)
			tt.corrupt(t, f, r, &c)
			if err := f.s.ValidateImplementationContract(context.Background(), c); err == nil {
				t.Fatal("corrupt contract accepted")
			}
		})
	}
}
func writeCurrent(t *testing.T, s *Service, r Record) {
	t.Helper()
	b, e := json.Marshal(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.db.Exec("UPDATE plans SET document=? WHERE id=?", b, r.ID); e != nil {
		t.Fatal(e)
	}
}

func TestLegacyAgreementProofSurvivesMigrationAndSourceObservation(t *testing.T) {
	f, r := agreedFixture(t, false)
	// Emulate existing on-disk JSON by removing only the newly additive fields.
	rows, err := f.s.db.Query("SELECT revision,document FROM plan_history WHERE id=? ORDER BY revision", r.ID)
	if err != nil {
		t.Fatal(err)
	}
	type historical struct {
		revision int64
		body     []byte
	}
	var history []historical
	for rows.Next() {
		var v historical
		if err = rows.Scan(&v.revision, &v.body); err != nil {
			t.Fatal(err)
		}
		var old map[string]json.RawMessage
		if err = json.Unmarshal(v.body, &old); err != nil {
			t.Fatal(err)
		}
		delete(old, "contract_generation")
		delete(old, "contract_events")
		v.body, err = json.Marshal(old)
		if err != nil {
			t.Fatal(err)
		}
		history = append(history, v)
	}
	if err = rows.Close(); err != nil {
		t.Fatal(err)
	}
	for _, v := range history {
		if _, err = f.s.db.Exec("UPDATE plan_history SET document=? WHERE id=? AND revision=?", v.body, r.ID, v.revision); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = f.s.db.Exec("UPDATE plans SET document=? WHERE id=?", history[len(history)-1].body, r.ID); err != nil {
		t.Fatal(err)
	}
	r, err = f.s.load(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	c := pinContract(t, f, r)
	if c.Generation != 0 || c.AgreementRevision != r.Revision {
		t.Fatal("legacy reconcile proof not found")
	}
	r, err = f.s.Cancel(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if next := pinContract(t, f, r); next.AgreementRevision != c.AgreementRevision {
		t.Fatal("noop cancel became a historical agreement")
	}
	r = driftPlan(t, f, r)
	if err = f.s.ValidateImplementationContract(context.Background(), c); err != nil {
		t.Fatal(err)
	}
	if r.ContractGeneration != 0 {
		t.Fatal("source observation changed legacy generation")
	}
}

func targetRequirements(t *testing.T, f *testFixture, target string) requirements.Record {
	t.Helper()
	req := f.requirements
	req.ID = strings.Repeat("b", 32)
	req.PreviousID = f.requirements.ID
	req.RepositoryPath = target
	req.FinalAssessment += "\nExplicit project target approved."
	snap, err := workspace.New(f.evidence).RequirementsSnapshot(context.Background(), f.source)
	if err != nil {
		t.Fatal(err)
	}
	req.Snapshot = snap
	f.reader.put(req)
	return req
}
func TestContextOnlyTargetAttachmentIsTransactionalAndPreservesAllowance(t *testing.T) {
	ctx := context.Background()
	f, r := agreedFixture(t, true)
	if _, err := f.s.ImplementationContract(ctx, r.ID); err == nil || !strings.Contains(err.Error(), "explicit project") {
		t.Fatalf("context-only entry: %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.source, "feature.txt"), []byte("target code"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "project")
	if err := os.Symlink(f.source, alias); err != nil {
		t.Fatal(err)
	}
	req := targetRequirements(t, f, alias)
	in := UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "attach", RequirementsID: req.ID, Plan: testPlan}
	invalid := in
	invalid.UnrelatedChanges = []ChangeReason{{Path: "feature.txt", Rationale: "Not applicable"}}
	if _, err := f.s.Update(ctx, invalid); err == nil {
		t.Fatal("attachment accepted unrelated_changes")
	}
	// A changed second eligibility check must leave all stage fields unbound.
	calls := 0
	f.reader.hook(func(_ context.Context, id string) error {
		if id == req.ID {
			calls++
			if calls == 2 {
				return errors.New("requirements changed")
			}
		}
		return nil
	})
	if _, err := f.s.Update(ctx, in); err == nil {
		t.Fatal("racing requirements accepted")
	}
	f.reader.hook(nil)
	unchanged, err := f.s.load(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if unchanged.RepositoryPath != "" || unchanged.Revision != r.Revision || unchanged.ContractGeneration != r.ContractGeneration {
		t.Fatal("failed attachment mutated stage")
	}
	next, err := f.s.Update(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(f.source)
	if err != nil {
		t.Fatal(err)
	}
	if next.RepositoryPath != canonical || next.Requirements.ID != req.ID || next.Used != r.Used || len(next.Attempts) != len(r.Attempts) || next.ContractGeneration != r.ContractGeneration+1 || len(next.Versions) != len(r.Versions)+1 || next.CodexEndorsed != "" {
		t.Fatal("attachment failed to atomically bind/preserve history")
	}
	replay, err := f.s.Update(ctx, in)
	if err != nil {
		t.Fatal(err)
	}
	if replay.Revision != next.Revision || replay.Used != next.Used {
		t.Fatal("duplicate attachment reset usage")
	}
	if _, err = f.s.ImplementationContract(ctx, next.ID); err == nil {
		t.Fatal("target attachment reused context-only agreement")
	}
	next = reviewPlan(t, f.s, next, "source-review")
	next = reconcilePlan(t, f.s, next, "source-reconcile", true, nil)
	pinContract(t, f, next)
	other := req
	other.ID = strings.Repeat("c", 32)
	other.PreviousID = req.ID
	other.RepositoryPath = t.TempDir()
	f.reader.put(other)
	if _, err = f.s.Update(ctx, UpdateInput{ID: next.ID, ExpectedRevision: next.Revision, RequestID: "switch-target", RequirementsID: other.ID, Plan: testPlan}); err == nil {
		t.Fatal("established target switched")
	}
}

func TestFreshnessDoesNotClassifyRequirementsRaceOrMissingSourceAsDrift(t *testing.T) {
	for _, mode := range []string{"requirements_race", "missing_source", "corrupt_rubric"} {
		t.Run(mode, func(t *testing.T) {
			f, r := agreedFixture(t, false)
			c := pinContract(t, f, r)
			if err := os.WriteFile(filepath.Join(f.source, "feature.txt"), []byte("change"), 0600); err != nil {
				t.Fatal(err)
			}
			want := "requirements_changed"
			switch mode {
			case "requirements_race":
				calls := 0
				f.reader.hook(func(_ context.Context, id string) error {
					calls++
					if calls == 2 {
						return errors.New("requirements unavailable")
					}
					return nil
				})
			case "missing_source":
				want = "source_unavailable"
				if err := os.RemoveAll(f.source); err != nil {
					t.Fatal(err)
				}
			case "corrupt_rubric":
				want = "corrupt_evidence"
				if err := os.Chmod(r.SkillArtifact, 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(r.SkillArtifact, []byte("changed"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			r, err := f.s.Status(context.Background(), r.ID)
			f.reader.hook(nil)
			if err != nil {
				t.Fatal(err)
			}
			if r.FreshnessReason != want {
				t.Fatalf("reason=%s want=%s", r.FreshnessReason, want)
			}
			if err = f.s.ValidateImplementationContract(context.Background(), c); err == nil {
				t.Fatal("non-source invalidation allowed continuity")
			}
		})
	}
}

func TestOwnerlessReviewAdvancesControlAndCannotRestorePriorProof(t *testing.T) {
	ctx := context.Background()
	f, r := agreedFixture(t, false)
	c := pinContract(t, f, r)
	// Persist the reservation that a process can leave behind before its worker
	// owns the job lock. Recovery must retain the uncertain call and revoke proof.
	r, err := f.s.edit(ctx, r.ID, func(v *Record) error {
		in := ReviewInput{ID: v.ID, ExpectedRevision: v.Revision, RequestID: "ownerless-review"}
		v.Status = "running"
		v.CodexEndorsed = ""
		v.Attempts = append(v.Attempts, Attempt{Number: len(v.Attempts) + 1, RequestID: in.RequestID, InputHash: inputOf(*v), PlanVersion: current(*v).Number, LaunchState: "reserved", Status: "running"})
		remember(v, "review", in.RequestID, in)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if r.ContractGeneration != c.Generation+1 {
		t.Fatal("reservation did not advance control")
	}
	recovered, err := f.s.Status(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if recovered.Status != "interrupted" || recovered.ContractGeneration != c.Generation+2 || recovered.Uncertain != 1 || recovered.Used != 2 || recovered.FreshnessReason != "control_changed" {
		t.Fatalf("owner loss: status=%s generation=%d used=%d uncertain=%d reason=%s", recovered.Status, recovered.ContractGeneration, recovered.Used, recovered.Uncertain, recovered.FreshnessReason)
	}
	if err = f.s.ValidateImplementationContract(ctx, c); err == nil {
		t.Fatal("owner loss restored earlier agreement")
	}
	again, err := f.s.Status(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.ContractGeneration != recovered.ContractGeneration {
		t.Fatal("duplicate recovery advanced control")
	}
}

func TestEntryRejectsRequirementsRaceAndPendingControlInvalidatesPinnedProof(t *testing.T) {
	ctx := context.Background()
	f, r := agreedFixture(t, false)
	calls := 0
	f.reader.hook(func(_ context.Context, _ string) error {
		calls++
		if calls == 2 {
			return errors.New("requirements changed during entry")
		}
		return nil
	})
	if _, err := f.s.ImplementationContract(ctx, r.ID); err == nil {
		t.Fatal("entry ignored racing requirements")
	}
	f.reader.hook(nil)
	entered, release := make(chan struct{}), make(chan struct{})
	first := true
	f.reader.hook(func(ctx context.Context, _ string) error {
		if first {
			first = false
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return ctx.Err()
			}
		}
		return nil
	})
	type result struct {
		contract Contract
		err      error
	}
	pinned := make(chan result, 1)
	go func() { c, e := f.s.ImplementationContract(ctx, r.ID); pinned <- result{c, e} }()
	<-entered
	control := make(chan error, 1)
	go func() {
		_, e := f.s.Continue(ctx, ContinueInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "concurrent-reopen", UserInstruction: "Review the same plan again."})
		control <- e
	}()
	close(release)
	got := <-pinned
	if got.err != nil {
		t.Fatal(got.err)
	}
	if err := <-control; err != nil {
		t.Fatal(err)
	}
	f.reader.hook(nil)
	if err := f.s.ValidateImplementationContract(ctx, got.contract); err == nil {
		t.Fatal("consumer recheck accepted concurrent explicit reopen")
	}
}

func TestTargetAttachmentFailedCaptureAndSaveLeaveStageUnbound(t *testing.T) {
	ctx := context.Background()
	f, r := agreedFixture(t, true)
	req := targetRequirements(t, f, filepath.Join(t.TempDir(), "missing"))
	in := UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "attach", RequirementsID: req.ID, Plan: testPlan}
	if _, err := f.s.Update(ctx, in); err == nil {
		t.Fatal("missing target captured")
	}
	req.RepositoryPath = f.source
	f.reader.put(req)
	parent := filepath.Join(f.s.data, "snapshots")
	before, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.db.Exec("CREATE TRIGGER reject_attachment BEFORE UPDATE ON plans BEGIN SELECT RAISE(ABORT, 'fixture save failure'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err = f.s.Update(ctx, in); err == nil {
		t.Fatal("failed transaction accepted")
	}
	if _, err = f.s.db.Exec("DROP TRIGGER reject_attachment"); err != nil {
		t.Fatal(err)
	}
	persisted, err := f.s.load(ctx, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.RepositoryPath != "" || persisted.Requirements.ID != r.Requirements.ID || persisted.Revision != r.Revision || persisted.ContractGeneration != r.ContractGeneration || len(persisted.Versions) != len(r.Versions) {
		t.Fatal("failed save left partial attachment")
	}
	after, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(after) != len(before) {
		t.Fatal("failed save retained unpublished snapshot")
	}
	if _, err = f.s.Update(ctx, in); err != nil {
		t.Fatalf("retry after atomic failure: %v", err)
	}
}
