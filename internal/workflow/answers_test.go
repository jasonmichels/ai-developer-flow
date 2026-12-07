package workflow_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"developeragent/internal/demo"
	"developeragent/internal/model"
	"developeragent/internal/store"
)

func TestSubmitClarificationAnswers(t *testing.T) {
	e, fixture, root := newEngine(t)
	task := seed(t, e, fixture, root)
	act(t, e, task.ID, model.Action{Kind: "analyze"})
	task = reach(t, e, task.ID, model.Clarification)
	// A saved review in the original text format must remain answerable.
	task.Requirements.Questions = "1. Which users?\n2. Which retention ideas should be included?"
	task.RequirementsHash = store.Hash(task.Requirements)
	if err := e.Store.Save(&task, task.State, "fixture", "Record a two-question review", nil); err != nil {
		t.Fatal(err)
	}
	answer := model.Action{Kind: "answer_questions", Hash: task.RequirementsHash, Revision: task.Revision, Answers: []string{"", demo.Clarification}}
	for _, bad := range []model.Action{
		{Kind: answer.Kind, Hash: "stale", Revision: task.Revision, Answers: answer.Answers},
		{Kind: answer.Kind, Hash: answer.Hash, Revision: task.Revision - 1, Answers: answer.Answers},
		{Kind: answer.Kind, Hash: answer.Hash, Revision: task.Revision, Answers: []string{"only one position"}},
		{Kind: answer.Kind, Hash: answer.Hash, Revision: task.Revision, Answers: []string{"", " \n "}},
		{Kind: answer.Kind, Hash: answer.Hash, Revision: task.Revision, Answers: []string{strings.Repeat("x", 256<<10), ""}},
	} {
		if _, err := e.Act(task.ID, bad); err == nil {
			t.Fatal("accepted invalid or stale answer submission")
		}
	}
	if d := detail(t, e, task.ID); d.Task.Revision != task.Revision || len(d.Decisions) != 0 {
		t.Fatal("an invalid submission changed the task")
	}
	updated := act(t, e, task.ID, answer)
	if updated.State != model.Intake || updated.Requirements != nil || updated.Scope != nil || updated.Plan != nil ||
		!strings.HasPrefix(updated.Description, task.Description) || updated.Description != updated.UserContext ||
		updated.SourceHash != store.Hash(updated.Description) || !strings.HasSuffix(updated.Description, "Question: Which retention ideas should be included?\nAnswer: "+demo.Clarification) {
		t.Fatalf("incorrect recorded specification or next state: %s\n%s", updated.State, updated.Description)
	}
	if _, err := e.Act(task.ID, answer); err == nil {
		t.Fatal("accepted repeated submission")
	}
	d := detail(t, e, task.ID)
	if len(d.Decisions) != 1 || d.Decisions[0].Kind != answer.Kind || d.Decisions[0].ArtifactHash != answer.Hash || updated.Revision != task.Revision+1 {
		t.Fatal("submission was not recorded once against the answered review")
	}
	reach(t, e, task.ID, model.AwaitingScope)
}

func TestLinkedClarificationAnswersSurviveIntake(t *testing.T) {
	const remote = "Free shipping boundary from remote issue"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			t.Errorf("unexpected external action: %s", r.Method)
		}
		if strings.HasSuffix(r.URL.Path, "/discussions") {
			_, _ = w.Write([]byte("[]"))
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]string{
			"title": "Shipping", "description": remote, "web_url": "http://" + r.Host + "/group/shipping/-/issues/1",
		})
	}))
	defer server.Close()
	for _, initial := range []string{"", "Existing local instructions."} {
		t.Run(initial, func(t *testing.T) {
			e, fixture, root := newEngine(t)
			seeded := seed(t, e, fixture, root)
			repo := detail(t, e, seeded.ID).Repository
			repo.GitLabProject = "group/shipping"
			repo, err := e.AddRepository(repo)
			if err != nil {
				t.Fatal(err)
			}
			settings, err := e.Settings()
			if err != nil {
				t.Fatal(err)
			}
			settings.GitLabURL = server.URL
			if err = e.Configure(settings); err != nil {
				t.Fatal(err)
			}
			task, err := e.CreateTask(model.NewTask{Title: "Linked issue", RepositoryID: repo.ID, Source: "#1", Description: initial, Implementer: "codex", Priority: 2})
			if err != nil {
				t.Fatal(err)
			}
			act(t, e, task.ID, model.Action{Kind: "analyze"})
			task = reach(t, e, task.ID, model.Clarification)
			before := act(t, e, task.ID, model.Action{Kind: "answer_questions", Hash: task.RequirementsHash, Revision: task.Revision, Answers: []string{demo.Clarification}})
			e.Tick(context.Background())
			after := detail(t, e, task.ID).Task
			if after.State != model.RequirementsReview || before.Description != after.Description || before.SourceHash != after.SourceHash ||
				strings.Count(after.Description, remote) != 1 || strings.Contains(after.UserContext, remote) ||
				strings.Count(after.Description, demo.Clarification) != 1 || !strings.HasPrefix(after.UserContext, initial) {
				t.Fatalf("linked issue text or local answers changed after intake: %s\n%s", after.State, after.Description)
			}
		})
	}
}
