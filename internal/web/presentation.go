package web

import (
	"fmt"
	"net/url"
	"os"
	"strings"

	"developeragent/internal/model"
)

// These helpers describe the controls the live dashboard can offer. The engine
// remains the authority and validates the task again when an action is posted.
func canRetry(t model.Task) bool {
	return !t.Simulated && (t.State == model.Failed || t.State == model.Blocked || t.State == model.Canceled)
}

func canRevise(t model.Task) bool { return !t.Simulated && !active(t.State) && !nativeHeld(t) }

func canDraft(t model.Task) bool { return t.Requirements != nil && !active(t.State) && !nativeHeld(t) }

// canClarify covers the analyze action: either begin intake or rerun a held
// analysis. Revising the specification is separately described by canRevise.
func canClarify(t model.Task) bool {
	return !t.Simulated && (t.State == model.Draft || t.State == model.Clarification)
}

func canAnswerQuestions(t model.Task) bool {
	return !t.Simulated && t.State == model.Clarification && t.Requirements != nil &&
		t.Requirements.Gate == "HOLD" && t.RequirementsHash != ""
}

type clarificationField struct{ Question, Detail, Answer string }

func (p page) ClarificationFields() []clarificationField {
	t := p.Detail.Task
	// A position identifies a question only within the displayed review.
	sameReview := p.Form.Get("kind") == "answer_questions" && p.Form.Get("hash") == t.RequirementsHash &&
		p.Form.Get("revision") == fmt.Sprint(t.Revision)
	var fields []clarificationField
	for i, prompt := range t.Requirements.ClarificationPrompts() {
		field := clarificationField{Question: prompt}
		if question, detail, ok := strings.Cut(prompt, "? "); ok {
			field.Question = question + "?"
			field.Detail = strings.TrimSpace(detail)
		}
		if sameReview {
			field.Answer = p.Form.Get(fmt.Sprintf("answer:%d", i))
		}
		fields = append(fields, field)
	}
	return fields
}

func canCancel(t model.Task) bool {
	return t.State != model.Completed && t.State != model.Canceled && !nativeHeld(t)
}

func canApproveScope(t model.Task) bool {
	return !t.Simulated && (t.State == model.AwaitingScope || t.State == model.Clarification) &&
		t.Requirements != nil && t.Requirements.Gate != "HOLD" && t.RequirementsHash != ""
}

func canApprovePlan(t model.Task) bool {
	return !t.Simulated && t.State == model.AwaitingPlan && t.Plan != nil &&
		len(t.Plan.OpenDecisions) == 0 && t.PlanHash != "" && t.ScopeHash != "" && t.Plan.ScopeHash == t.ScopeHash
}

func canPost(t model.Task, s model.Settings) bool {
	return !t.Simulated && !active(t.State) && !nativeHeld(t) && s.AllowGitLabPost &&
		t.Source != "" && t.DraftComment != "" && t.CommentHash != "" && t.CommentURL == "" &&
		s.GitLabTokenEnv != "" && os.Getenv(s.GitLabTokenEnv) != ""
}

type ProgressStep struct {
	Number                     int
	Key, Label, Detail, Status string
}

func progress(t model.Task) []ProgressStep {
	steps := []ProgressStep{
		{Number: 1, Key: "intake", Label: "Intake", Detail: "Understand the request"},
		{Number: 2, Key: "scope", Label: "Scope", Detail: "You choose what to build"},
		{Number: 3, Key: "plan", Label: "Plan", Detail: "You approve the approach"},
		{Number: 4, Key: "build", Label: "Build", Detail: "Implement and run checks"},
		{Number: 5, Key: "review", Label: "Review", Detail: "Independent peer review"},
		{Number: 6, Key: "verify", Label: "Verify", Detail: "Match results to requirements"},
		{Number: 7, Key: "handoff", Label: "Handoff", Detail: "You accept the final result"},
	}
	index := stageIndex(t)
	evidence := []bool{
		t.Requirements != nil,
		t.Scope != nil && t.ScopeHash != "",
		t.Plan != nil && t.ApprovedPlanHash != "" && t.ApprovedPlanHash == t.PlanHash,
		t.SnapshotHash != "" && (len(t.Checks) > 0 || len(t.Reviews) > 0 || t.Verification != nil),
		len(t.Reviews) > 0,
		t.Verification != nil && t.Verification.Recommendation == "READY_FOR_HUMAN_REVIEW",
		t.State == model.Completed,
	}
	for i := range steps {
		steps[i].Status = "upcoming"
		if (i < index || t.State == model.Completed) && evidence[i] {
			steps[i].Status = "complete"
		} else if i == index {
			steps[i].Status = "current"
			if t.State == model.Failed || t.State == model.Blocked || t.State == model.Escalated || t.State == model.Canceled {
				steps[i].Detail = "Stopped · " + label(t.State)
			}
		}
	}
	return steps
}

func stageIndex(t model.Task) int {
	s := t.State
	if nativeHeld(t) {
		return 3
	}
	if (s == model.Failed || s == model.Blocked || s == model.Canceled) && active(t.ResumeState) {
		s = t.ResumeState
	}
	switch s {
	case model.Draft, model.Intake, model.RequirementsReview, model.Clarification:
		return 0
	case model.AwaitingScope:
		return 1
	case model.Planning, model.AwaitingPlan:
		return 2
	case model.Queued, model.Implementing, model.Testing, model.Rework:
		return 3
	case model.PeerReview:
		return 4
	case model.Verifying:
		return 5
	case model.Ready, model.Completed:
		return 6
	}
	// Escalation can happen in several phases. Infer only from retained evidence,
	// never from a fictional percentage or a presumed successful next phase.
	switch {
	case t.Verification != nil:
		return 5
	case len(t.Reviews) > 0:
		return 4
	case t.Worktree != "" || t.SnapshotHash != "":
		return 3
	case t.Plan != nil || t.Scope != nil:
		return 2
	case t.Requirements != nil:
		return 1
	default:
		return 0
	}
}

type NextStep struct{ Title, Text, Href, Action string }

func nextStep(t model.Task) NextStep {
	n := NextStep{Title: label(t.State), Text: t.Reason, Action: "View task"}
	tab := "overview"
	switch t.State {
	case model.Draft:
		n.Title, n.Text, n.Action = "Start with requirements", "Analyze the request and repository before choosing scope. This step does not edit code.", "Review task"
	case model.Intake, model.RequirementsReview:
		n.Title, n.Text, n.Action, tab = "Understanding the request", "The agent is examining the source and requirements. Your scope decision comes next.", "View requirements", "requirements"
	case model.AwaitingScope:
		n.Title, n.Text, n.Action, tab = "Choose the scope", "Include, defer, or exclude each requirement. Approving scope starts read-only planning.", "Review scope", "requirements"
	case model.Clarification:
		n.Title, n.Text, n.Action, tab = "Clarification needed", t.Reason, "View requirements", "requirements"
		if canAnswerQuestions(t) {
			n.Text, n.Action = "Answer the reviewer’s questions to continue requirements review.", "Answer questions"
		}
	case model.Planning:
		n.Title, n.Text, n.Action, tab = "Preparing your implementation plan", "The agent is mapping the approved requirements to code changes, risks, and checks. Implementation waits for your approval.", "View plan", "plan"
	case model.AwaitingPlan:
		n.Title, n.Text, n.Action, tab = "Review the implementation plan", "Check the approach, affected files, and acceptance checks. Approval queues isolated implementation.", "Review plan", "plan"
		if t.NativeFirst {
			n.Text = "Check the approach, affected files, and acceptance checks. Approval prepares a native workspace for you to implement with your coding assistant."
		}
		if t.Plan != nil && len(t.Plan.OpenDecisions) > 0 {
			n.Title, n.Text = "Resolve the plan’s open decisions", "The plan cannot be approved while decisions remain open. Review them and revise the task context to request a new plan."
		}
	case model.Queued:
		n.Title, n.Text = "Approved and queued", "Implementation will start when the worker is available. Scope and plan approvals are recorded."
		if t.NativeFirst {
			n.Title, n.Text, n.Action, tab = "Preparing your native workspace", "The app is preparing an isolated worktree. You will implement the approved plan in your native coding tool.", "View native workspace", "native"
		}
	case model.Pausing:
		n.Title, n.Text, n.Action, tab = "Stopping automation for your handoff", "Wait for the active process to finish cleanup. Native editing becomes available once the task is under your control.", "View handoff", "native"
	case model.NativeControl:
		n.Title, n.Text, n.Action, tab = "You control implementation", "Continue in your native coding tool. When you finish, stop its active turns and return the candidate for checks and independent review.", "Open native workspace", "native"
	case model.Implementing, model.Rework:
		n.Title, n.Text, n.Action = "Implementation in progress", "The agent is working in an isolated copy. Checks and independent review follow before handoff.", "View activity"
	case model.Testing:
		n.Title, n.Text, n.Action, tab = "Running verification commands", "Inspect the actual command results. Earlier attempts remain in the history.", "View checks", "results"
	case model.PeerReview:
		n.Title, n.Text, n.Action, tab = "Independent review in progress", "The reviewer is checking the approved scope, code changes, and test evidence.", "View review", "reviews"
	case model.Verifying:
		n.Title, n.Text, n.Action, tab = "Checking the final evidence", "Requirements, checks, and review findings are being reconciled before your final review.", "View verification", "results"
	case model.Ready:
		n.Title, n.Text, n.Action, tab = "Review the completed work", "Inspect the final diff, checks, and remaining risks, then accept the handoff. This does not push, merge, or deploy.", "Review results", "results"
		if t.NativeFirst {
			n.Title, n.Text, n.Action, tab = "Review complete. Your commit decision.", "The review cycle is complete. Inspect the evidence and return to your native coding assistant to decide how to commit.", "Return to "+label(t.Implementer), "native"
			if !currentFinalEvidence(t) {
				n.Title, n.Text, n.Action = "Renew the review evidence", "The retained review is not bound to this candidate. Return the work through fresh checks and review before preparing the final native handoff.", "Review next steps"
			}
		}
	case model.Completed:
		n.Title, n.Text, n.Action, tab = "Handoff accepted", "Your review is recorded. The branch and evidence remain available for your normal release process.", "View results", "results"
		if t.NativeFirst {
			n.Action, tab = "Return to "+label(t.Implementer), "native"
		}
	case model.Canceled:
		n.Title, n.Text, n.Action = "Task stopped", "The worktree and evidence were retained. Review the stopping point and provide a reason before retrying.", "Review stopping point"
	case model.Failed, model.Blocked:
		n.Title, n.Action = "Resolve the stopping condition", "Review and retry"
		if n.Text == "" {
			n.Text = "Inspect the run details, fix the stopping condition, then record what changed before retrying."
		}
	case model.Escalated:
		n.Title, n.Action, tab = "Your judgment is needed", "Review findings", "reviews"
		if t.Verification != nil {
			tab, n.Action = "results", "Review verification"
		}
		if n.Text == "" {
			n.Text = "Review the evidence and revise the specification to resolve the disagreement. An escalation cannot be retried unchanged."
		}
	}
	if t.Simulated {
		n.Text += " This task is a simulated demonstration; create a new task for live execution."
	}
	fragment := "#task-content"
	if canAnswerQuestions(t) {
		fragment = "#answer-questions"
	}
	n.Href = "/tasks/" + url.PathEscape(t.ID) + "?tab=" + tab + fragment
	return n
}

func taskBucket(s model.State) string {
	if s == model.Ready {
		return "ready"
	}
	if needsDecision(s) {
		return "needs-decision"
	}
	if active(s) {
		return "running"
	}
	if s == model.Completed || s == model.Canceled {
		return "completed"
	}
	return "draft"
}

func runOutcome(r model.Run) string {
	if r.Error != "" {
		return "Run failed"
	}
	if r.Completed {
		return "Turn completed"
	}
	if r.ExitCode == 0 {
		return "Completion not confirmed"
	}
	if r.ExitCode < 0 {
		return "Run did not complete"
	}
	return fmt.Sprintf("Process failed · exit %d", r.ExitCode)
}

func runTone(r model.Run) string {
	if r.Error != "" {
		return "danger"
	}
	if r.Completed {
		return "success"
	}
	if r.ExitCode == 0 {
		return "warning"
	}
	return "danger"
}

func humanLabel(v any) string {
	s := fmt.Sprint(v)
	labels := map[string]string{
		"codex": "Codex", "claude": "Claude", "gitlab": "GitLab", "cli": "CLI",
		"draft": "Not started", "intake": "Reading task context", "requirements_review": "Reviewing requirements",
		"awaiting_scope_approval": "Scope approval needed", "planning": "Preparing plan", "awaiting_plan_approval": "Plan approval needed",
		"queued": "Queued to build", "implementing": "Building", "testing": "Running checks", "peer_review": "Independent review",
		"rework": "Addressing findings", "verifying": "Verifying requirements", "ready_for_human_review": "Ready for your review",
		"completed": "Handoff accepted", "awaiting_clarification": "Clarification needed", "blocked": "Blocked", "failed": "Run failed",
		"canceled": "Stopped", "escalated": "Decision needed", "included": "Included", "deferred": "Deferred", "excluded": "Excluded",
		"pausing": "Preparing native handoff", "native_control": "You have control",
		"native_takeover": "Native control requested", "native_prepare": "Native chat prepared", "native_return": "Returned for review", "native_finish": "Prepared commit discussion",
		"dual-agent-review": "Independent review", "requirements-review": "Requirements review", "implementation-plan": "Implementation plan", "engineering-verification": "Final verification",
		"post_comment": "GitLab comment approved", "revise_scope": "Specification revised", "complete": "Handoff accepted",
	}
	if text, ok := labels[strings.ToLower(s)]; ok {
		return text
	}
	s = strings.ToLower(strings.ReplaceAll(s, "_", " "))
	if s == "" {
		return "—"
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
