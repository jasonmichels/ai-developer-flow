package implementation

import (
	"encoding/json"
	"strings"
	"testing"

	"developeragent/internal/workspace"
)

func TestConsultationCheckEvidenceExcludesNativeJournalMetadata(t *testing.T) {
	exit := 0
	raw, err := json.Marshal([]Operation{{
		ID: "private-operation-id", Kind: "check", Owner: "private-owner-token", CycleID: "private-cycle-id",
		CheckID: "race", Status: "passed",
		Before: workspace.Snapshot{Hash: "before-source", Path: "/private/stage-before"},
		After:  workspace.Snapshot{Hash: "after-source", Path: "/private/stage-after"},
		Evidence: &RecordInput{
			RequestID: "private-request", ToolReference: "private-tool-reference",
			Argv: []string{"go", "test"}, ExitCode: &exit, Output: "race suite passed",
		},
	}})
	if err != nil {
		t.Fatal(err)
	}
	b, err := consultationChecksDocument(Candidate{}, raw)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "private") ||
		!strings.Contains(string(b), "before-source") ||
		!strings.Contains(string(b), "race suite passed") {
		t.Fatalf("unexpected consultation check evidence: %s", b)
	}
}
