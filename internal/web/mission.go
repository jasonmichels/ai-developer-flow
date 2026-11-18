package web

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"developeragent/internal/model"
	"developeragent/internal/store"
)

// MissionStage describes placement, not successful completion. A stopped task
// stays at its recorded stopping point; the map never invents percentage progress.
type MissionStage struct {
	Number              int
	Key, Label, Caption string
	Tasks               []model.Task
	Count               int
}

func missionMap(tasks []model.Task) []MissionStage {
	stages := []MissionStage{
		{Number: 1, Key: "intake", Label: "Intake", Caption: "Understand the outcome"},
		{Number: 2, Key: "scope", Label: "Scope", Caption: "Your first decision"},
		{Number: 3, Key: "plan", Label: "Plan", Caption: "Approve the approach"},
		{Number: 4, Key: "build", Label: "Build", Caption: "Implement and test"},
		{Number: 5, Key: "review", Label: "Review", Caption: "Independent challenge"},
		{Number: 6, Key: "verify", Label: "Verify", Caption: "Establish the evidence"},
		{Number: 7, Key: "handoff", Label: "Handoff", Caption: "Your final review"},
	}
	for _, task := range tasks {
		i := stageIndex(task)
		stages[i].Tasks = append(stages[i].Tasks, task)
		stages[i].Count++
	}
	return stages
}

func missionStageKey(task model.Task) string {
	return [...]string{"intake", "scope", "plan", "build", "review", "verify", "handoff"}[stageIndex(task)]
}

type MissionSummary struct {
	Title, Detail, ActiveLabel, FocusID           string
	ActiveCount, DecisionCount, ReadyCount, Total int
}

func missionSummary(tasks []model.Task) MissionSummary {
	s := MissionSummary{Total: len(tasks), ActiveLabel: "In progress or queued"}
	var focus *model.Task
	for i := range tasks {
		task := &tasks[i]
		switch taskBucket(task.State) {
		case "needs-decision":
			s.DecisionCount++
		case "running":
			s.ActiveCount++
		case "ready":
			s.ReadyCount++
		}
		if focus == nil || missionFocusBefore(*task, *focus) {
			focus = task
		}
	}
	if focus != nil {
		s.FocusID = focus.ID
	}
	switch {
	case s.DecisionCount > 0:
		s.Title = "Your next decision moves the work forward."
		s.Detail = fmt.Sprintf("%s need your judgment. Select a mission to inspect the evidence and next action.", counted(s.DecisionCount, "task", "tasks"))
		if s.DecisionCount == 1 {
			s.Detail = "One task needs your judgment. Select it to inspect the evidence and next action."
		}
	case s.ActiveCount > 0:
		s.Title = "Your work is moving through the system."
		s.Detail = fmt.Sprintf("%s in progress or queued. Follow each task from the original request to its final review.", counted(s.ActiveCount, "task is", "tasks are"))
	case s.ReadyCount > 0:
		s.Title = "The next move is your final review."
		s.Detail = fmt.Sprintf("%s ready for your review. Inspect the actual changes, checks, and remaining risks.", counted(s.ReadyCount, "task is", "tasks are"))
	case s.Total > 0:
		s.Title = "A clear view of every mission."
		s.Detail = "Select a task to see its stopping point, recorded evidence, and next step."
	default:
		s.Title = "Start with the outcome you want."
		s.Detail = "Add a task to begin requirements analysis. You choose the scope and approve the plan before code changes."
	}
	return s
}

func missionFocusBefore(a, b model.Task) bool {
	rank := func(t model.Task) int {
		switch taskBucket(t.State) {
		case "needs-decision":
			return 0
		case "running":
			return 1
		case "ready":
			return 2
		case "draft":
			return 3
		default:
			return 4
		}
	}
	if rank(a) != rank(b) {
		return rank(a) < rank(b)
	}
	if a.Priority != b.Priority {
		return a.Priority > b.Priority
	}
	if !a.UpdatedAt.Equal(b.UpdatedAt) {
		return a.UpdatedAt.Before(b.UpdatedAt)
	}
	return a.ID < b.ID
}

type EvidenceFact struct{ Label, Value, Detail, Tone string }

// These are summaries of recorded evidence, not an alternate release gate.
func taskEvidence(t model.Task) []EvidenceFact {
	scope := EvidenceFact{Label: "Scope", Value: "Not approved", Detail: "Choose what belongs in this task.", Tone: "muted"}
	scopeCurrent := t.Scope != nil && t.ScopeHash != "" && t.ScopeHash == store.Hash(t.Scope) &&
		t.Scope.SourceHash == t.SourceHash && t.Scope.ReviewHash == t.RequirementsHash
	if scopeCurrent {
		scope.Value, scope.Detail, scope.Tone = counted(len(t.Scope.Requirements), "requirement", "requirements"), "Human-approved scope for this source version.", "success"
	} else if t.Scope != nil || t.ScopeHash != "" {
		scope.Value, scope.Detail, scope.Tone = "Needs renewal", "The recorded approval does not match the current source or scope.", "warning"
	}

	plan := EvidenceFact{Label: "Plan", Value: "Not approved", Detail: "Implementation waits for your approval.", Tone: "muted"}
	if scopeCurrent && t.Plan != nil && t.ApprovedPlanHash != "" && t.PlanHash == store.Hash(t.Plan) &&
		t.ApprovedPlanHash == t.PlanHash && t.Plan.ScopeHash == t.ScopeHash {
		plan.Value, plan.Detail, plan.Tone = "Approved", "The implementation plan matches the approved scope.", "success"
	} else if t.ApprovedPlanHash != "" {
		plan.Value, plan.Detail, plan.Tone = "Needs renewal", "The recorded approval no longer matches the current plan and scope.", "warning"
	} else if t.Plan != nil {
		plan.Detail = "A proposed plan is available for human review."
	}

	checks := EvidenceFact{Label: "Checks", Value: "No current results", Detail: "No checks have been recorded for the current candidate.", Tone: "muted"}
	passed, failed, previous := 0, 0, 0
	for _, check := range t.Checks {
		if t.SnapshotHash == "" || check.SnapshotHash != t.SnapshotHash {
			previous++
		} else if check.ExitCode == 0 {
			passed++
		} else {
			failed++
		}
	}
	if passed+failed > 0 {
		checks.Value = fmt.Sprintf("%d / %d passed", passed, passed+failed)
		checks.Detail, checks.Tone = "Latest check attempt against the current candidate.", "success"
		if failed > 0 {
			checks.Detail, checks.Tone = counted(failed, "check failed", "checks failed")+" on the current candidate.", "danger"
		}
	}
	if previous > 0 {
		checks.Detail += " " + counted(previous, "result has", "results have") + " no matching current source version."
		if passed+failed == 0 {
			checks.Tone = "warning"
		}
	}

	review := EvidenceFact{Label: "Review", Value: "Not reviewed", Detail: "Independent review follows implementation and checks.", Tone: "muted"}
	if len(t.Reviews) > 0 {
		latest := t.Reviews[len(t.Reviews)-1]
		unresolved, material := 0, 0
		for _, finding := range latest.Findings {
			if finding.Status != "verified" {
				unresolved++
				if finding.Severity == "critical" || finding.Severity == "high" || finding.Severity == "medium" {
					material++
				}
			}
		}
		review.Value, review.Tone = counted(unresolved, "unresolved finding", "unresolved findings"), "success"
		review.Detail = fmt.Sprintf("Latest review · round %d · %s.", latest.Round, counted(material, "material finding", "material findings"))
		if unresolved > 0 {
			review.Tone = "warning"
		}
		if material > 0 || len(latest.ScopeDrift) > 0 {
			review.Tone = "danger"
		}
		if len(latest.ScopeDrift) > 0 {
			review.Detail += " Scope changes need review."
		}
		if latest.Reviewer == "" || latest.Reviewer != t.Reviewer || latest.Reviewer == t.Implementer {
			review.Value, review.Detail, review.Tone = "Needs review", "The latest record does not identify the assigned independent reviewer.", "warning"
		}
		if t.SnapshotHash == "" || latest.SnapshotHash != t.SnapshotHash {
			review.Value, review.Detail, review.Tone = "Needs fresh review", "Previous findings are retained; the latest review is not bound to the current candidate.", "warning"
		}
	}

	changes := EvidenceFact{Label: "Changes", Value: "No snapshot", Detail: "Changed paths appear after implementation is captured.", Tone: "muted"}
	if t.SnapshotHash != "" {
		changes.Value, changes.Detail, changes.Tone = counted(len(t.ChangedFiles), "path", "paths"), "Captured in candidate "+short(t.SnapshotHash)+".", "info"
	}

	verification := EvidenceFact{Label: "Verification", Value: "Pending", Detail: "Requirements need final evidence-based verification.", Tone: "muted"}
	if t.Verification != nil {
		verified := 0
		for _, criterion := range t.Verification.Criteria {
			if criterion.Status == "verified" {
				verified++
			}
		}
		verification.Value = fmt.Sprintf("%d / %d verified", verified, len(t.Verification.Criteria))
		verification.Detail, verification.Tone = "Verifier recommendation: "+label(t.Verification.Recommendation)+".", "warning"
		if t.Verification.Recommendation == string(model.Ready) && verified > 0 && verified == len(t.Verification.Criteria) && len(t.Verification.ScopeDrift) == 0 {
			verification.Tone = "success"
		}
		if t.SnapshotHash == "" || t.Verification.SnapshotHash != t.SnapshotHash {
			verification.Value, verification.Detail, verification.Tone = "Needs renewal", "Final verification is not bound to the current candidate.", "warning"
		}
	}
	if nativeHeld(t) {
		checks = EvidenceFact{Label: "Checks", Value: "Awaiting return", Detail: "Previous results remain in the record. Fresh checks run when you return native work.", Tone: "muted"}
		review = EvidenceFact{Label: "Review", Value: "Needs fresh review", Detail: "Native work must return for independent review, even if the previous candidate passed.", Tone: "muted"}
		verification = EvidenceFact{Label: "Verification", Value: "Pending", Detail: "Final evidence will be renewed after native work returns.", Tone: "muted"}
	} else if t.Native != nil && !t.Native.ReturnedAt.IsZero() && (t.State == model.Testing || t.State == model.PeerReview) {
		review = EvidenceFact{Label: "Review", Value: "Fresh review pending", Detail: "The app is checking the returned candidate; earlier findings remain in Peer review.", Tone: "info"}
	}
	facts := []EvidenceFact{scope, plan, checks, review, changes, verification}
	if t.Simulated {
		for i := range facts {
			facts[i].Detail += " Simulation record."
		}
	}
	return facts
}

type MissionProvider struct {
	Name, Role, Status string
	Active             bool
}

func missionProvider(t model.Task, provider string) MissionProvider {
	p := MissionProvider{Name: label(provider), Role: "Unassigned", Status: "Not assigned to this task"}
	if provider != "codex" && provider != "claude" {
		return p
	}
	if provider == t.Implementer {
		p.Role = "Implementer"
	} else if provider == t.Reviewer {
		p.Role = "Independent reviewer"
	} else {
		return p
	}
	if t.Simulated {
		p.Status = "Simulated record"
		return p
	}
	owner, action := "", ""
	switch t.State {
	case model.RequirementsReview:
		owner, action = t.Implementer, "Reviewing requirements"
	case model.Planning:
		owner, action = t.Implementer, "Planning approved scope"
	case model.Implementing:
		owner, action = t.Implementer, "Implementing the plan"
	case model.Rework:
		owner, action = t.Implementer, "Addressing review findings"
	case model.PeerReview:
		owner, action = t.Reviewer, "Reviewing the candidate"
	case model.Verifying:
		owner, action = t.Reviewer, "Verifying final evidence"
	}
	if owner == provider {
		p.Status, p.Active = action, true
		return p
	}
	if owner != "" {
		p.Status = "Waiting for " + label(owner)
		return p
	}
	switch t.State {
	case model.Draft:
		p.Status = "Awaiting requirements analysis"
	case model.Intake:
		p.Status = "Host is collecting context"
	case model.Testing:
		p.Status = "Host is running checks"
	case model.Queued:
		p.Status = "Waiting for the worker"
	case model.Pausing:
		p.Status = "Stopping for native handoff"
	case model.NativeControl:
		p.Status = "Automation paused · you have control"
		if t.Native != nil && t.Native.Provider == provider {
			p.Status = "Native workspace · activity not monitored"
		}
	case model.Ready:
		p.Status = "Awaiting your final review"
	case model.Completed:
		p.Status = "Handoff accepted"
	case model.Canceled:
		p.Status = "Task stopped"
	default:
		p.Status = "Waiting for your decision"
	}
	return p
}

func taskStageLink(t model.Task, key string) string {
	tab := "overview"
	switch key {
	case "build":
		if t.NativeFirst || nativeHeld(t) {
			tab = "native"
		}
	case "intake", "scope":
		tab = "requirements"
	case "plan":
		tab = "plan"
	case "review":
		tab = "reviews"
	case "verify", "handoff":
		tab = "results"
	}
	return "/tasks/" + url.PathEscape(t.ID) + "?" + url.Values{"tab": {tab}}.Encode()
}

func counted(n int, singular, plural string) string {
	word := plural
	if n == 1 {
		word = singular
	}
	return strings.Join([]string{strconv.Itoa(n), word}, " ")
}
