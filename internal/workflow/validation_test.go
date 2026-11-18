package workflow

import (
	"strings"
	"testing"

	"developeragent/internal/model"
	"developeragent/internal/store"
)

func TestRequirementsAdapterRejectsMissingEvidenceAndUnknownFields(t *testing.T) {
	r := model.Requirements{Gate: "PARTIALLY READY", Outcome: "Reduce manual triage", Markdown: "Original human-readable review", Items: []model.Requirement{{ID: "R1", Text: "Reuse existing queue", Source: "ticket paragraph 1", Evidence: "Stated", Classification: "READY", Impact: "Medium", Reason: "Provides the stated outcome", Acceptance: []string{"Queue retains task after restart"}}, {ID: "R2", Text: "Build an unrelated service", Source: "ticket paragraph 2", Evidence: "Unknown", Classification: "CHALLENGE", Impact: "High", Reason: "No stated outcome requires another service"}}}
	if err := validateRequirements(r); err != nil {
		t.Fatal(err)
	}
	r.Items[0].Source = ""
	if err := validateRequirements(r); err == nil {
		t.Fatal("missing source accepted")
	}
	var out model.Requirements
	for _, raw := range []string{`{"gate":"HOLD","approve":true}`, `{} trailing`, `{} {}`} {
		if err := decode(raw, &out); err == nil {
			t.Fatalf("unsafe/malformed output accepted: %q", raw)
		}
	}
}
func TestReleaseRequiresActualEvidenceAndCurrentApprovals(t *testing.T) {
	scope := model.Scope{Requirements: []model.Requirement{{ID: "R1"}}}
	plan := model.Plan{ScopeHash: store.Hash(scope)}
	task := model.Task{Implementer: "codex", Reviewer: "claude", Scope: &scope, ScopeHash: store.Hash(scope), Plan: &plan, ApprovedPlanHash: store.Hash(plan), SnapshotHash: "snapshot", Checks: []model.Check{{Name: "tests", ExitCode: 0, SnapshotHash: "snapshot"}}, Reviews: []model.Review{{Reviewer: "claude", SnapshotHash: "snapshot"}}, Verification: &model.Verification{SnapshotHash: "snapshot", Recommendation: "READY_FOR_HUMAN_REVIEW", Criteria: []model.Criterion{{RequirementID: "R1", Status: "verified", Evidence: "Boundary tests passed at 99, 100 and 101", CheckNames: []string{"tests"}}}}}
	if err := releaseGate(task); err != nil {
		t.Fatal(err)
	}
	task.Checks[0].ExitCode = 1
	if err := releaseGate(task); err == nil {
		t.Fatal("model recommendation overrode failed tests")
	}
	task.Checks[0].ExitCode = 0
	task.Verification.Criteria[0].CheckNames = []string{"invented"}
	if err := releaseGate(task); err == nil {
		t.Fatal("unexecuted test evidence accepted")
	}
	task.Verification.Criteria[0].CheckNames = []string{"tests"}
	task.Checks[0].SnapshotHash = "old"
	if err := releaseGate(task); err == nil {
		t.Fatal("stale test evidence accepted")
	}
	task.Checks[0].SnapshotHash = "snapshot"
	task.Reviews[0].SnapshotHash = "old"
	if err := releaseGate(task); err == nil {
		t.Fatal("stale independent review accepted")
	}
	task.Reviews[0].SnapshotHash = "snapshot"
	task.Verification.SnapshotHash = "old"
	if err := releaseGate(task); err == nil {
		t.Fatal("stale final verification accepted")
	}
	task.Verification.SnapshotHash = "snapshot"
	task.Reviews[0].Findings = []model.Finding{{ID: "F1", Severity: "high", Status: "fixed"}}
	if err := releaseGate(task); err == nil {
		t.Fatal("implementer self-reported fix accepted without reviewer verification")
	}
}
func TestRedactionAndPathBoundaries(t *testing.T) {
	t.Setenv("CUSTOM_GITLAB_TOKEN", "a-very-private-token")
	v := Redact("value a-very-private-token Bearer abcdefghijklmnop glpat-abcdefghijk")
	if strings.Contains(v, "a-very-private-token") || strings.Contains(v, "abcdefghijk") {
		t.Fatal("secret persisted")
	}
	for _, p := range []string{"../outside", "/tmp/out", "a/../../out", "a\\b", "."} {
		if safeRelative(p) {
			t.Fatal("unsafe path accepted", p)
		}
	}
}

func TestReviewCannotVerifyNewFindingsOrDowngradeOpenRisk(t *testing.T) {
	old := model.Review{Findings: []model.Finding{{ID: "old", Severity: "critical", Status: "open"}, {ID: "omitted", Severity: "high", Status: "open"}}}
	next := model.Review{Findings: []model.Finding{{ID: "new", Severity: "high", Status: "verified"}, {ID: "old", Severity: "low", Status: "open"}}}
	reconcileReview(&next, []model.Review{old})
	if next.Findings[0].Status != "open" || next.Findings[1].Severity != "critical" || len(next.Findings) != 3 || next.Findings[2].ID != "omitted" {
		t.Fatalf("review lost unresolved risk: %+v", next)
	}
}
