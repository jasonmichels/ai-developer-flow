package web

import (
	"strings"
	"testing"

	"developeragent/internal/model"
)

func TestRecoveryControlsMatchWorkflowStates(t *testing.T) {
	for _, test := range []struct {
		state model.State
		retry bool
	}{
		{model.Canceled, true}, {model.Blocked, true}, {model.Failed, true},
		{model.Escalated, false}, {model.Ready, false}, {model.Completed, false},
	} {
		task := model.Task{State: test.state}
		if got := canRetry(task); got != test.retry {
			t.Errorf("retry for %s: got %v, want %v", test.state, got, test.retry)
		}
		if !canRevise(task) {
			t.Errorf("inactive %s should permit revised context", test.state)
		}
	}
	if canCancel(model.Task{State: model.Canceled}) || canCancel(model.Task{State: model.Completed}) {
		t.Fatal("already finished tasks should not offer cancellation")
	}
	if !canCancel(model.Task{State: model.Ready}) {
		t.Fatal("an unaccepted handoff may still be stopped")
	}
}

func TestActiveTasksOnlyOfferCancellation(t *testing.T) {
	t.Setenv("ENGINEER_UI_TEST_TOKEN", "fixture-token")
	settings := model.DefaultSettings()
	settings.AllowGitLabPost, settings.GitLabTokenEnv = true, "ENGINEER_UI_TEST_TOKEN"
	for _, state := range []model.State{model.Intake, model.RequirementsReview, model.Planning, model.Queued, model.Implementing, model.Testing, model.PeerReview, model.Rework, model.Verifying} {
		task := model.Task{State: state, Requirements: &model.Requirements{}, Source: "42", DraftComment: "Question", CommentHash: "hash"}
		if canRevise(task) || canRetry(task) || canDraft(task) || canClarify(task) || canPost(task, settings) || canApprovePlan(task) || canApproveScope(task) {
			t.Errorf("active %s exposes a record-changing control", state)
		}
		if !canCancel(task) {
			t.Errorf("active %s should permit stopping", state)
		}
	}
}

func TestApprovalControlsExplainKnownBlockers(t *testing.T) {
	task := model.Task{State: model.AwaitingPlan, ScopeHash: "scope", PlanHash: "plan", Plan: &model.Plan{ScopeHash: "scope"}}
	if !canApprovePlan(task) {
		t.Fatal("current plan should be reviewable")
	}
	task.Plan.OpenDecisions = []string{"Choose the compatibility policy"}
	if canApprovePlan(task) || !strings.Contains(nextStep(task).Text, "cannot be approved") {
		t.Fatal("open decisions must disable approval and explain the next step")
	}
	task.Plan.OpenDecisions = nil
	task.Plan.ScopeHash = "old-scope"
	if canApprovePlan(task) {
		t.Fatal("stale plan must not expose approval")
	}
	task = model.Task{State: model.Clarification, RequirementsHash: "review", Requirements: &model.Requirements{Gate: "HOLD"}}
	if canApproveScope(task) || !canClarify(task) || !canRevise(task) {
		t.Fatal("held requirements need clarification/reanalysis, not approval")
	}
	task.Requirements.Gate = "PARTIALLY READY"
	if !canApproveScope(task) {
		t.Fatal("a non-held clarification can accept an explicit limited scope")
	}
	task.Simulated = true
	if canApproveScope(task) || canApprovePlan(task) || canRevise(task) || canClarify(task) || canRetry(task) {
		t.Fatal("simulation records must not offer live execution actions")
	}
	if !canDraft(task) {
		t.Fatal("copy-ready draft generation is allowed for simulation records")
	}
}

func TestGitLabPostControlRequiresActualSetup(t *testing.T) {
	t.Setenv("ENGINEER_UI_TEST_TOKEN", "fixture-token")
	settings := model.DefaultSettings()
	settings.GitLabTokenEnv = "ENGINEER_UI_TEST_TOKEN"
	task := model.Task{State: model.AwaitingScope, Source: "42", DraftComment: "Question", CommentHash: "hash"}
	if canPost(task, settings) {
		t.Fatal("posting is disabled by default")
	}
	settings.AllowGitLabPost = true
	if !canPost(task, settings) {
		t.Fatal("configured exact draft should offer explicit posting")
	}
	task.CommentURL = "https://gitlab.example/comment"
	if canPost(task, settings) {
		t.Fatal("already posted draft must not offer another post")
	}
	task.CommentURL = ""
	t.Setenv("ENGINEER_UI_TEST_TOKEN", "")
	if canPost(task, settings) {
		t.Fatal("missing token must not offer a post action")
	}
}

func TestAgentOutcomeUsesProtocolCompletionAndErrors(t *testing.T) {
	for _, test := range []struct {
		run           model.Run
		outcome, tone string
	}{
		{model.Run{Completed: true, ExitCode: 0}, "Turn completed", "success"},
		{model.Run{Completed: true, ExitCode: -1}, "Turn completed", "success"},
		{model.Run{Completed: true, ExitCode: 0, Error: "Invalid structured output"}, "Run failed", "danger"},
		{model.Run{ExitCode: 0}, "Completion not confirmed", "warning"},
		{model.Run{ExitCode: -1}, "Run did not complete", "danger"},
		{model.Run{ExitCode: 2}, "Process failed · exit 2", "danger"},
	} {
		if got := runOutcome(test.run); got != test.outcome || runTone(test.run) != test.tone {
			t.Errorf("run %#v: got %q/%q, want %q/%q", test.run, got, runTone(test.run), test.outcome, test.tone)
		}
	}
}

func TestProgressRequiresEvidenceAndRetainsStoppedPhase(t *testing.T) {
	task := model.Task{State: model.Blocked, ResumeState: model.Implementing, Requirements: &model.Requirements{}, Scope: &model.Scope{}, ScopeHash: "scope", Plan: &model.Plan{}, PlanHash: "plan", ApprovedPlanHash: "plan"}
	steps := progress(task)
	if len(steps) != 7 || steps[3].Status != "current" || steps[3].Detail != "Stopped · Blocked" {
		t.Fatalf("blocked implementation loses its phase: %#v", steps)
	}
	for i := 0; i < 3; i++ {
		if steps[i].Status != "complete" {
			t.Errorf("evidenced phase %d should be complete", i)
		}
	}
	for i := 4; i < len(steps); i++ {
		if steps[i].Status != "upcoming" {
			t.Errorf("unexecuted phase %d must remain upcoming", i)
		}
	}
	for _, step := range progress(model.Task{State: model.Completed}) {
		if step.Number < 7 && step.Status == "complete" {
			t.Fatal("a terminal status alone must not fabricate completed evidence")
		}
	}
}

func TestPresentationNamesAndTaskFilters(t *testing.T) {
	if label("codex") != "Codex" || label("GitLab") != "GitLab" || label(model.AwaitingScope) != "Scope approval needed" || label("included") != "Included" {
		t.Fatal("human-facing labels lost product names or action context")
	}
	for state, want := range map[model.State]string{model.Ready: "ready", model.AwaitingPlan: "needs-decision", model.Implementing: "running", model.Completed: "completed", model.Canceled: "completed", model.Draft: "draft"} {
		if got := taskBucket(state); got != want {
			t.Errorf("bucket %s = %s, want %s", state, got, want)
		}
	}
	step := nextStep(model.Task{ID: "task-1", State: model.Clarification})
	if step.Href != "/tasks/task-1?tab=requirements" || step.Action != "Resolve questions" {
		t.Fatal("clarification must link directly to its requirements view")
	}
}

func TestRenderedControlsRespectRecoveryAndApprovalGates(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	for _, test := range []struct {
		state model.State
		retry bool
	}{
		{model.Canceled, true}, {model.Blocked, true}, {model.Failed, true}, {model.Escalated, false},
	} {
		f.detail.Task.State = test.state
		page := b.request("GET", "/tasks/task-1", nil, "")
		if page.Code != 200 {
			t.Fatalf("render %s: %d", test.state, page.Code)
		}
		if got := strings.Contains(page.Body.String(), `name="kind" value="retry"`); got != test.retry {
			t.Errorf("retry form for %s = %v, want %v", test.state, got, test.retry)
		}
	}
	f.detail.Task.State = model.Implementing
	page := b.request("GET", "/tasks/task-1?tab=requirements", nil, "")
	for _, action := range []string{"draft_questions", "request_changes", "post_comment", "refresh_ticket"} {
		if strings.Contains(page.Body.String(), `name="kind" value="`+action+`"`) {
			t.Errorf("active phase rendered %s control", action)
		}
	}
	if strings.Contains(page.Body.String(), `name="decision:R1"`) || strings.Contains(page.Body.String(), "Approve scope →") {
		t.Fatal("active phase rendered editable scope approval controls")
	}
	f.detail.Task.State = model.AwaitingPlan
	f.detail.Task.Plan.ScopeHash = f.detail.Task.ScopeHash
	f.detail.Task.Plan.OpenDecisions = []string{"Resolve compatibility"}
	page = b.request("GET", "/tasks/task-1?tab=plan", nil, "")
	if page.Code != 200 || strings.Contains(page.Body.String(), `name="kind" value="approve_plan"`) || !strings.Contains(page.Body.String(), "Resolve compatibility") {
		t.Fatal("plan approval must be withheld while visible decisions remain open")
	}
}
