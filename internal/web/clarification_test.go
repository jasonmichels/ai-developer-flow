package web

import (
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"developeragent/internal/demo"
	"developeragent/internal/model"
	"developeragent/internal/store"
	"developeragent/internal/workflow"
)

func TestAnswerQuestionsFromRequirementsTab(t *testing.T) {
	root := t.TempDir()
	db, err := store.Open(filepath.Join(root, "workflow.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	engine := workflow.New(db, root)
	engine.Agent = demo.Agent{}
	task, err := demo.Seed(t.Context(), engine, "../../testdata/fixture-repo", filepath.Join(root, "repos"), "codex")
	if err != nil {
		t.Fatal(err)
	}
	b := newBrowser(t, engine)
	path := "/tasks/" + task.ID
	actions := path + "/actions?tab=requirements"
	const origin = "http://127.0.0.1:8747"
	if w := b.request("POST", actions, url.Values{"csrf": {b.csrf}, "kind": {"analyze"}}, origin); w.Code != http.StatusSeeOther {
		t.Fatalf("start requirements review: %d", w.Code)
	}
	engine.Tick(t.Context())
	engine.Tick(t.Context())
	held, err := engine.GetTask(task.ID)
	if err != nil || held.Task.State != model.Clarification {
		t.Fatalf("expected clarification: state=%s err=%v", held.Task.State, err)
	}
	form := b.request("GET", path+"?tab=requirements", nil, "").Body.String()
	fields := url.Values{
		"csrf": {b.csrf}, "kind": {"answer_questions"}, "hash": {held.Task.RequirementsHash},
		"revision": {strconv.Itoa(held.Task.Revision)}, "answer:0": {demo.Clarification},
	}
	for _, name := range []string{"kind", "hash", "revision"} {
		if !strings.Contains(form, `name="`+name+`" value="`+fields.Get(name)+`"`) {
			t.Fatalf("missing current %s in clarification form", name)
		}
	}
	if !strings.Contains(form, `name="answer:0"`) {
		t.Fatal("missing answer field")
	}
	w := b.request("POST", actions, fields, origin)
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != path+"?tab=requirements#task-content" {
		t.Fatalf("submit answers: %d, location %q", w.Code, w.Header().Get("Location"))
	}
	engine.Tick(t.Context())
	engine.Tick(t.Context())
	reviewed, err := engine.GetTask(task.ID)
	if err != nil || reviewed.Task.State != model.AwaitingScope || reviewed.Task.Scope != nil {
		t.Fatalf("answers should trigger review and wait for scope approval: state=%s err=%v", reviewed.Task.State, err)
	}
}
