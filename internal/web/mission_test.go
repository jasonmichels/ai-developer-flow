package web

import (
	"errors"
	"html/template"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"developeragent/internal/model"
	"developeragent/internal/store"
)

func TestMissionMapRetainsActualStoppingPoints(t *testing.T) {
	tasks := []model.Task{
		{ID: "new", State: model.Draft},
		{ID: "scope", State: model.AwaitingScope},
		{ID: "plan", State: model.Planning},
		{ID: "stopped", State: model.Blocked, ResumeState: model.Implementing},
		{ID: "review", State: model.PeerReview},
		{ID: "verify", State: model.Verifying},
		{ID: "done", State: model.Completed},
		{ID: "disputed", State: model.Escalated, Reviews: []model.Review{{Round: 1}}},
	}
	before := append([]model.Task(nil), tasks...)
	stages := missionMap(tasks)
	steps := progress(model.Task{})
	if len(stages) != 7 || stages[3].Tasks[0].ID != "stopped" || stages[4].Count != 2 {
		t.Fatalf("map misplaced paused/active work: %#v", stages)
	}
	for i, stage := range stages {
		if steps[i].Key != stage.Key {
			t.Fatalf("task progress and mission map disagree: %q / %q", steps[i].Key, stage.Key)
		}
		if stage.Number != i+1 || stage.Count != len(stage.Tasks) {
			t.Fatalf("stage count does not represent its tasks: %#v", stage)
		}
		for _, task := range stage.Tasks {
			if missionStageKey(task) != stage.Key {
				t.Fatalf("selected task and global map disagree: %s / %s", task.ID, stage.Key)
			}
		}
	}
	if !reflect.DeepEqual(before, tasks) {
		t.Fatal("presentation changed the source task list")
	}
}

type paletteService struct {
	*fakeService
	calls int
	err   error
}

func (s *paletteService) ListTasks() ([]model.Task, error) {
	s.calls++
	return s.tasks, s.err
}

func TestNavigationTaskLookupIsOptionalAndAuthenticated(t *testing.T) {
	for _, test := range []struct {
		name      string
		page      page
		err       error
		wantCalls int
		wantBody  string
	}{
		{"task page", page{View: "task", CSRF: "session"}, nil, 1, "task-1"},
		{"settings page", page{View: "settings", CSRF: "session"}, nil, 1, "task-1"},
		{"login", page{View: "login", CSRF: "login-csrf"}, nil, 0, ""},
		{"unauthenticated", page{View: "task"}, nil, 0, ""},
		{"queue already loaded empty", page{View: "queue", CSRF: "session"}, nil, 0, ""},
		{"supplied list", page{View: "task", CSRF: "session", Tasks: []model.Task{{ID: "supplied"}}}, nil, 0, "supplied"},
		{"lookup unavailable", page{View: "task", CSRF: "session"}, errors.New("list unavailable"), 1, ""},
	} {
		t.Run(test.name, func(t *testing.T) {
			service := &paletteService{fakeService: fixture(), err: test.err}
			server := Server{service: service, templates: template.Must(template.New("layout").Parse(`{{range .Tasks}}{{.ID}}{{end}}`))}
			response := httptest.NewRecorder()
			server.render(response, 200, test.page)
			if response.Code != 200 || response.Body.String() != test.wantBody || service.calls != test.wantCalls {
				t.Fatalf("optional navigation lookup changed page behavior: status=%d body=%q calls=%d", response.Code, response.Body.String(), service.calls)
			}
		})
	}
}

func TestMissionFocusPrioritizesDecisionsWithoutDoubleCounting(t *testing.T) {
	now := time.Now()
	tasks := []model.Task{
		{ID: "ready", State: model.Ready, Priority: 3},
		{ID: "active", State: model.Implementing, Priority: 3},
		{ID: "queued", State: model.Queued, Priority: 1},
		{ID: "scope-new", State: model.AwaitingScope, Priority: 2, UpdatedAt: now},
		{ID: "scope-old", State: model.AwaitingScope, Priority: 2, UpdatedAt: now.Add(-time.Hour)},
		{ID: "draft", State: model.Draft, Priority: 3},
	}
	before := append([]model.Task(nil), tasks...)
	summary := missionSummary(tasks)
	if summary.Total != 6 || summary.ActiveCount != 2 || summary.DecisionCount != 2 || summary.ReadyCount != 1 || summary.FocusID != "scope-old" {
		t.Fatalf("wrong summary or focus: %#v", summary)
	}
	if !strings.Contains(summary.ActiveLabel, "queued") || !reflect.DeepEqual(before, tasks) {
		t.Fatal("queue claim is misleading or summary reordered caller data")
	}
	for _, test := range []struct {
		tasks []model.Task
		focus string
	}{
		{nil, ""},
		{tasks[:3], "active"},
		{tasks[:1], "ready"},
		{[]model.Task{{ID: "closed", State: model.Completed}, {ID: "draft", State: model.Draft}}, "draft"},
	} {
		if got := missionSummary(test.tasks).FocusID; got != test.focus {
			t.Errorf("focus = %q, want %q", got, test.focus)
		}
	}
}

func approvedMission() model.Task {
	t := model.Task{SourceHash: "source", RequirementsHash: "requirements", Implementer: "codex", Reviewer: "claude", SnapshotHash: "candidate"}
	t.Scope = &model.Scope{SourceHash: t.SourceHash, ReviewHash: t.RequirementsHash, Requirements: []model.Requirement{{ID: "R1"}}}
	t.ScopeHash = store.Hash(t.Scope)
	t.Plan = &model.Plan{Summary: "Implement one change", ScopeHash: t.ScopeHash}
	t.PlanHash = store.Hash(t.Plan)
	t.ApprovedPlanHash = t.PlanHash
	return t
}

func evidenceByLabel(task model.Task, name string) EvidenceFact {
	for _, fact := range taskEvidence(task) {
		if fact.Label == name {
			return fact
		}
	}
	return EvidenceFact{}
}

func TestMissionEvidenceCannotReuseStaleApprovalsOrChecks(t *testing.T) {
	task := approvedMission()
	if evidenceByLabel(task, "Scope").Tone != "success" || evidenceByLabel(task, "Plan").Value != "Approved" {
		t.Fatal("current recorded approvals should be visible")
	}
	task.Checks = []model.Check{{Name: "old-pass", ExitCode: 0, SnapshotHash: "old"}, {Name: "current-pass", ExitCode: 0, SnapshotHash: "candidate"}, {Name: "current-fail", ExitCode: 1, SnapshotHash: "candidate"}}
	checks := evidenceByLabel(task, "Checks")
	if checks.Value != "1 / 2 passed" || checks.Tone != "danger" || !strings.Contains(checks.Detail, "1 result has no matching") {
		t.Fatalf("stale or failed checks appeared successful: %#v", checks)
	}
	task.SnapshotHash = "new-candidate"
	if checks = evidenceByLabel(task, "Checks"); checks.Tone == "success" || checks.Value != "No current results" {
		t.Fatal("previous checks were reused for a changed candidate")
	}
	task.SourceHash = "changed-source"
	if evidenceByLabel(task, "Scope").Value != "Needs renewal" || evidenceByLabel(task, "Plan").Value != "Needs renewal" {
		t.Fatal("changed source retained current approval presentation")
	}
	task = approvedMission()
	task.Plan.Summary = "An unapproved change"
	if evidenceByLabel(task, "Plan").Value == "Approved" {
		t.Fatal("mutated plan content kept its approval label")
	}
}

func TestMissionEvidenceUsesLatestIndependentReview(t *testing.T) {
	task := approvedMission()
	task.Reviews = []model.Review{
		{Round: 1, Reviewer: "claude", SnapshotHash: task.SnapshotHash, Findings: []model.Finding{{ID: "F1", Severity: "high", Status: "open"}}},
		{Round: 2, Reviewer: "claude", SnapshotHash: task.SnapshotHash, Findings: []model.Finding{{ID: "F1", Severity: "high", Status: "verified"}, {ID: "F2", Severity: "low", Status: "open"}}},
	}
	review := evidenceByLabel(task, "Review")
	if review.Value != "1 unresolved finding" || review.Tone != "warning" || !strings.Contains(review.Detail, "round 2 · 0 material") {
		t.Fatalf("historical findings were double-counted: %#v", review)
	}
	task.Reviews[1].Findings[0].Status = "fixed"
	if review = evidenceByLabel(task, "Review"); review.Tone != "danger" || !strings.Contains(review.Detail, "1 material finding") {
		t.Fatal("implementer-reported fixed finding was treated as independently verified")
	}
	task.Reviews[1].Reviewer = "codex"
	if review = evidenceByLabel(task, "Review"); review.Value != "Needs review" {
		t.Fatal("self review was presented as independent")
	}
	task.Simulated = true
	for _, fact := range taskEvidence(task) {
		if !strings.Contains(fact.Detail, "Simulation record") {
			t.Fatalf("simulation context lost in %s", fact.Label)
		}
	}
}

func TestMissionProvidersDoNotInventLiveAgentActivity(t *testing.T) {
	for _, state := range []model.State{model.Intake, model.Testing, model.Queued, model.AwaitingScope, model.Ready, model.Completed, model.Failed} {
		task := model.Task{State: state, Implementer: "codex", Reviewer: "claude"}
		if missionProvider(task, "codex").Active || missionProvider(task, "claude").Active {
			t.Errorf("%s should not show a model as actively executing", state)
		}
	}
	for state, owner := range map[model.State]string{model.RequirementsReview: "codex", model.Planning: "codex", model.Implementing: "codex", model.Rework: "codex", model.PeerReview: "claude", model.Verifying: "claude"} {
		task := model.Task{State: state, Implementer: "codex", Reviewer: "claude"}
		if !missionProvider(task, owner).Active {
			t.Errorf("%s ownership should match phase execution", state)
		}
		task.Simulated = true
		if got := missionProvider(task, owner); got.Active || got.Status != "Simulated record" {
			t.Errorf("simulated %s became live: %#v", state, got)
		}
	}
}

func TestMissionStageLinksRemainLocalAndReadOnly(t *testing.T) {
	task := model.Task{ID: "task/odd?value"}
	if got := taskStageLink(task, "review"); got != "/tasks/task%2Fodd%3Fvalue?tab=reviews" {
		t.Fatalf("task identifier was not escaped: %q", got)
	}
	if got := taskStageLink(task, "https://elsewhere.example"); !strings.HasSuffix(got, "?tab=overview") {
		t.Fatal("unknown stage became a navigation target")
	}
}
