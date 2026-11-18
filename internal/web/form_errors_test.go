package web

import (
	"errors"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"developeragent/internal/model"
)

func TestFormValueRetainsExplicitEmptyInput(t *testing.T) {
	form := url.Values{"empty": {""}, "text": {"  exact text\n"}, "empty-list": {}}
	for _, test := range []struct{ key, want string }{{"missing", "default"}, {"empty", ""}, {"empty-list", ""}, {"text", "  exact text\n"}} {
		if got := formValue(form, test.key, "default"); got != test.want {
			t.Errorf("formValue(%s) = %q, want %q", test.key, got, test.want)
		}
	}
}

func TestRejectedTaskCreationPreservesEscapedInputs(t *testing.T) {
	f := fixture()
	f.createError = errors.New("Fixture task validation failed")
	b := newBrowser(t, f)
	title := `Fix "quotes" <script>task</script>`
	description := "Keep these requirements\n<img src=x onerror=alert(1)>"
	form := url.Values{"csrf": {b.csrf}, "title": {title}, "description": {description}, "source": {"!42"}, "repository_id": {"repo-1"}, "implementer": {"claude"}, "priority": {"3"}}
	w := b.request("POST", "/tasks", form, "http://127.0.0.1:8747")
	if w.Code != http.StatusBadRequest {
		t.Fatalf("expected rejected task: %d", w.Code)
	}
	body := w.Body.String()
	for _, value := range []string{title, description, "!42"} {
		if !strings.Contains(body, html.EscapeString(value)) {
			t.Errorf("submitted value was not retained safely: %q", value)
		}
	}
	for _, value := range []string{"claude", "3"} {
		if !regexp.MustCompile(`<option[^>]*value="` + value + `"[^>]*\bselected\b`).MatchString(body) {
			t.Errorf("submitted selection %q lost", value)
		}
	}
	if strings.Contains(body, "<script>task</script>") || strings.Contains(body, "<img src=x") {
		t.Fatal("submitted task content became HTML")
	}
}

func TestRejectedTaskActionPreservesDecisionsAndRevisedText(t *testing.T) {
	f := fixture()
	f.actionError = errors.New("Fixture action validation failed")
	b := newBrowser(t, f)
	rationale := "Keep <script>rationale</script> as text"
	w := b.request("POST", "/tasks/task-1/actions?tab=requirements", url.Values{"csrf": {b.csrf}, "kind": {"approve_scope"}, "hash": {"req-hash"}, "decision:R1": {"deferred"}, "rationale": {rationale}}, "http://127.0.0.1:8747")
	body := w.Body.String()
	if w.Code != http.StatusBadRequest || !strings.Contains(body, html.EscapeString(rationale)) || !regexp.MustCompile(`<option[^>]*value="deferred"[^>]*\bselected\b`).MatchString(body) {
		t.Fatal("failed scope approval did not preserve the rationale and explicit decision")
	}
	revised := "New specification\n</textarea><script>replacement</script>"
	w = b.request("POST", "/tasks/task-1/actions?tab=requirements", url.Values{"csrf": {b.csrf}, "kind": {"request_changes"}, "text": {revised}, "rationale": {rationale}}, "http://127.0.0.1:8747")
	body = w.Body.String()
	if w.Code != http.StatusBadRequest || !strings.Contains(body, html.EscapeString(revised)) || strings.Contains(body, "<script>replacement</script>") {
		t.Fatal("failed revision must preserve the exact text as escaped content")
	}
}

func TestRejectedRepositoryStaysOnSetupWithoutReprobing(t *testing.T) {
	for _, invalidJSON := range []bool{false, true} {
		t.Run(map[bool]string{false: "repository_validation", true: "malformed_json"}[invalidJSON], func(t *testing.T) {
			f := fixture()
			f.repositoryError = errors.New("Fixture repository validation failed")
			b := newBrowser(t, f)
			checks := `[{"name":"tests","argv":["node","-e","<script>command</script>"]}]`
			if invalidJSON {
				checks = `[{"name":"tests", unfinished`
			}
			name, path := "Repository <example>", "/tmp/repository with spaces"
			w := b.request("POST", "/repositories", url.Values{"csrf": {b.csrf}, "name": {name}, "path": {path}, "base_branch": {"develop"}, "gitlab_project": {"team/application"}, "checks": {checks}}, "http://127.0.0.1:8747")
			body := w.Body.String()
			if w.Code != http.StatusBadRequest || !strings.Contains(body, `data-view="settings"`) || !strings.Contains(body, `id="repositories"`) {
				t.Fatalf("invalid repository did not stay in setup: %d", w.Code)
			}
			for _, value := range []string{name, path, "develop", "team/application", checks} {
				if !strings.Contains(body, html.EscapeString(value)) {
					t.Errorf("repository field lost: %q", value)
				}
			}
			if f.capabilityCalls != 0 || strings.Contains(body, "<script>command</script>") {
				t.Fatal("repository error reprobed providers or rendered unsafe command text")
			}
		})
	}
}

func TestReadyHandoffShowsCompletedVerification(t *testing.T) {
	task := model.Task{State: model.Ready, Verification: &model.Verification{Recommendation: string(model.Ready)}}
	steps := progress(task)
	if steps[5].Status != "complete" || steps[6].Status != "current" {
		t.Fatalf("ready handoff must show verification complete and handoff current: %#v", steps)
	}
	task.Verification.Recommendation = "NEEDS_ATTENTION"
	if progress(task)[5].Status == "complete" {
		t.Fatal("unsuccessful verification must not be represented as complete")
	}
}
