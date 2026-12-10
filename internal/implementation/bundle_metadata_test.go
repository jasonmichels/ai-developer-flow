package implementation

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"developeragent/internal/planning"
	"developeragent/internal/workspace"
)

func TestReviewDocumentsPreserveEvidenceWithoutRepeatedInventories(t *testing.T) {
	files := make([]string, 3500)
	for i := range files {
		files[i] = fmt.Sprintf("packages/claims/lifecycle/internal/generated/reference/case_%05d.go", i)
	}
	baseline := workspace.Snapshot{Hash: "baseline-hash", Files: files, Path: "/private/local-snapshot-baseline", BaseSHA: "base-commit"}
	candidate := workspace.Snapshot{Hash: "candidate-hash", Files: files, Path: "/private/local-snapshot-candidate", Skipped: []string{"local-config"}}
	intermediate := workspace.Snapshot{Hash: "intermediate-hash", Files: files, Path: "/private/local-snapshot-intermediate"}
	contractSource := workspace.Snapshot{Hash: "contract-hash", Files: files, Path: "/private/local-snapshot-contract"}
	r := Record{
		Baseline: baseline,
		Contract: planning.Contract{
			Snapshot:     contractSource,
			Requirements: planning.RequirementRef{Report: "R1: Preserve reopened claims.", Context: "The lifecycle is shared across intake channels."},
			Plan:         planning.PlanVersion{Text: "Verify the changed lifecycle.", Snapshot: baseline},
			Observations: []planning.SourceObservation{
				{Snapshot: contractSource, Reasons: []planning.ChangeReason{{Path: "status.go", Rationale: "State the observed scope."}}},
			},
		},
	}
	for i := 0; i < 60; i++ {
		r.Operations = append(r.Operations, Operation{
			ID: fmt.Sprintf("edit-%d", i), Kind: "edit", Before: baseline, After: intermediate, Status: "passed",
			ChangedPaths: []string{"status.go"}, Rationale: "Record the edit.",
		})
	}
	oldCheck := Operation{
		ID: "old-check", Kind: "check", Status: "failed", Before: baseline, After: intermediate,
		Evidence: &RecordInput{Output: "historical native output"},
	}
	wantExit := 0
	latestCheck := Operation{
		ID: "selected-check", Kind: "check", CheckID: "lifecycle", Status: "passed", Before: intermediate, After: candidate,
		Evidence:    &RecordInput{Argv: []string{"go", "test", "./..."}, Output: "selected complete native output", ExitCode: &wantExit},
		InputBefore: map[string]string{"fixture.dat": "input-before"},
		InputAfter:  map[string]string{"fixture.dat": "input-after"},
	}
	r.Operations = append(r.Operations, oldCheck, latestCheck)
	p := Candidate{
		Snapshot: candidate, ScopeReason: "Verified in-scope lifecycle update.",
		CheckIDs:            []string{latestCheck.ID},
		CheckApplicability:  map[string]string{"lifecycle": "passed/current (native reported evidence)"},
		Checks:              []CheckSpec{{ID: "lifecycle", Requirements: []string{"R1"}, Required: true, InputScope: "files", InputFiles: []string{"fixture.dat"}}},
		Coverage:            []Coverage{{TransitionID: "transition", Kind: "task", OperationID: "edit-0", Path: "status.go", Before: "before-hash", After: "after-hash"}},
		Findings:            []Finding{{ID: "C1", Summary: "Cover reopened claims."}},
		Responses:           []Response{{FindingID: "C1", Disposition: "fixed", Rationale: "Added a lifecycle check."}},
		Limitations:         []string{"No live claims were used."},
		BlockingLimitations: []string{"Provider verification remains pending."},
	}
	one, err := json.Marshal(r.Operations[0])
	if err != nil {
		t.Fatal(err)
	}
	if len(one)*60 <= 4<<20 {
		t.Fatal("fixture must reproduce metadata larger than the old limit")
	}

	docs, err := reviewDocuments(r, p, "exact unified diff", []Operation{latestCheck})
	if err != nil {
		t.Fatal(err)
	}
	// Newly sealed evidence identifies the actual coordinator while retaining the legacy fixture below.
	authored := p
	authored.Author = "antigravity"
	current, err := reviewDocuments(r, authored, "exact unified diff", []Operation{latestCheck})
	if err != nil {
		t.Fatal(err)
	}
	var currentContext struct {
		Author    string     `json:"candidate_author"`
		Responses []Response `json:"coordinator_responses"`
	}
	loadReviewDocument(t, current, "review-context.json", &currentContext)
	if currentContext.Author != "antigravity" || !reflect.DeepEqual(currentContext.Responses, p.Responses) {
		t.Fatal("wrong author or responses in sealed evidence")
	}
	total, copies := 0, 0
	for name, doc := range docs {
		total += len(doc)
		copies += bytes.Count(doc, []byte(latestCheck.Evidence.Output))
		if bytes.Contains(doc, []byte(files[0])) || bytes.Contains(doc, []byte("/private/local-snapshot-")) {
			t.Fatalf("redundant snapshot inventory or local path in %s", name)
		}
	}
	if copies != 1 || total > 128<<10 {
		t.Fatalf("wanted one native result payload and compact metadata, got %d copies and %d bytes", copies, total)
	}
	var index reviewSourceIndex
	loadReviewDocument(t, docs, "source-identities.json", &index)
	if index.Baseline.Hash != baseline.Hash || index.Candidate.Hash != candidate.Hash || index.Contract.Hash != contractSource.Hash {
		t.Fatalf("source anchors changed: %+v", index)
	}
	for _, s := range []struct {
		snapshot  workspace.Snapshot
		directory []string
	}{
		{baseline, []string{"baseline"}}, {candidate, []string{"source"}},
		{contractSource, []string{"contract-source"}}, {intermediate, nil},
	} {
		entry := index.Snapshots[s.snapshot.Hash]
		if entry.FileCount != len(files) || entry.BaseSHA != s.snapshot.BaseSHA ||
			!slices.Equal(entry.Skipped, s.snapshot.Skipped) || !slices.Equal(entry.Directories, s.directory) {
			t.Fatalf("source metadata changed for %s: %+v", s.snapshot.Hash, entry)
		}
	}

	var native []Operation // The consultation reader must continue to accept this wire format.
	loadReviewDocument(t, docs, "native-evidence.json", &native)
	if len(native) != 1 || native[0].ID != latestCheck.ID || native[0].Before.Hash != intermediate.Hash ||
		native[0].After.Hash != candidate.Hash || native[0].Evidence == nil ||
		native[0].Evidence.Output != latestCheck.Evidence.Output || native[0].Evidence.ExitCode == nil || *native[0].Evidence.ExitCode != 0 ||
		native[0].InputAfter["fixture.dat"] != "input-after" {
		t.Fatalf("native check evidence changed: %+v", native)
	}
	var journal []struct {
		Operation
		NativeEvidenceID string `json:"native_evidence_id"`
	}
	loadReviewDocument(t, docs, "operations.json", &journal)
	if len(journal) != len(r.Operations) || journal[0].After.Hash != intermediate.Hash ||
		journal[60].Evidence == nil || journal[60].Evidence.Output != oldCheck.Evidence.Output ||
		journal[61].NativeEvidenceID != latestCheck.ID || journal[61].Evidence != nil {
		t.Fatalf("journal lost operation history or repeated the selected result: %d operations", len(journal))
	}
	var contract planning.Contract
	loadReviewDocument(t, docs, "contract.json", &contract)
	if contract.Snapshot.Hash != contractSource.Hash || contract.Plan.Snapshot.Hash != baseline.Hash ||
		contract.Requirements != r.Contract.Requirements || contract.Plan.Text != r.Contract.Plan.Text || len(contract.Observations) != 1 ||
		contract.Observations[0].Reasons[0].Path != "status.go" {
		t.Fatalf("contract evidence changed: %+v", contract)
	}
	var checks []CheckSpec
	var coverage []Coverage
	var applicability map[string]string
	loadReviewDocument(t, docs, "checks.json", &checks)
	loadReviewDocument(t, docs, "coverage.json", &coverage)
	loadReviewDocument(t, docs, "check-applicability.json", &applicability)
	if !reflect.DeepEqual(checks, p.Checks) || !slices.Equal(coverage, p.Coverage) || !reflect.DeepEqual(applicability, p.CheckApplicability) {
		t.Fatal("checks, applicability or coverage changed")
	}
	if r.Operations[61].Evidence.Output != latestCheck.Evidence.Output || len(r.Operations[61].After.Files) != len(files) ||
		string(docs["diff.md"]) != "exact unified diff" {
		t.Fatal("review packing must preserve durable journal data and supplied diff")
	}
	var context struct {
		CheckIDs            []string   `json:"check_ids"`
		ScopeReason         string     `json:"scope_reason"`
		Findings            []Finding  `json:"prior_findings"`
		Responses           []Response `json:"codex_responses"`
		Limitations         []string   `json:"limitations"`
		BlockingLimitations []string   `json:"blocking_limitations"`
	}
	loadReviewDocument(t, docs, "review-context.json", &context)
	if !slices.Equal(context.CheckIDs, p.CheckIDs) || context.ScopeReason != p.ScopeReason ||
		!slices.Equal(context.Findings, p.Findings) || !slices.Equal(context.Responses, p.Responses) ||
		!slices.Equal(context.Limitations, p.Limitations) || !slices.Equal(context.BlockingLimitations, p.BlockingLimitations) {
		t.Fatalf("saved candidate context changed: %+v", context)
	}
}

func loadReviewDocument(t *testing.T, docs map[string][]byte, name string, out any) {
	t.Helper()
	if err := json.Unmarshal(docs[name], out); err != nil {
		t.Fatalf("read %s: %v", name, err)
	}
}
