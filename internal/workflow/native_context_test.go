package workflow

import (
	"os"
	"strings"
	"testing"

	"developeragent/internal/model"
)

func TestNativeContextPreservesCompleteApprovedBoundaries(t *testing.T) {
	e := New(nil, t.TempDir())
	task := model.Task{ID: "context-task", Scope: &model.Scope{Requirements: []model.Requirement{{ID: "R1", Text: strings.Repeat("scope boundary ", 6000) + "SCOPE_END_MUST_SURVIVE"}}}, Plan: &model.Plan{Markdown: strings.Repeat("approved plan ", 6000) + "PLAN_END_MUST_SURVIVE"}, Reviews: []model.Review{{Summary: strings.Repeat("review evidence ", 6000)}}}
	e.beginNativeHandoff(&task, "codex")
	if _, err := e.writeNativeContext(&task, false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(task.Native.ContextPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "SCOPE_END_MUST_SURVIVE") || !strings.Contains(string(data), "PLAN_END_MUST_SURVIVE") {
		t.Fatal("native context truncated approved scope or plan")
	}
	if !strings.Contains(string(data), "[TRUNCATED:") || len(data) > 512<<10 {
		t.Fatal("supporting evidence was not explicitly bounded")
	}
	task.Scope.Requirements[0].Text = strings.Repeat("x", 256<<10)
	if _, err = e.writeNativeContext(&task, false); err == nil || !strings.Contains(err.Error(), "renew approvals") {
		t.Fatal("oversized approved scope was silently truncated or accepted")
	}
}
