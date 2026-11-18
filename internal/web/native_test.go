package web

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"developeragent/internal/model"
)

func TestNativeAPICannotUseBrowserSessionOrApproveWork(t *testing.T) {
	f := fixture()
	h, err := New(f, testToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, method, token, origin, fetch, body string
		want                                     int
	}{
		{"missing credential", "GET", "", "", "", "", 401},
		{"wrong credential", "GET", "wrong", "", "", "", 401},
		{"browser origin", "GET", testToken, "http://127.0.0.1:8747", "", "", 403},
		{"browser metadata", "GET", testToken, "", "same-origin", "", 403},
		{"read context", "GET", testToken, "", "", "", 200},
		{"scope approval denied", "POST", testToken, "", "", `{"kind":"approve_scope"}`, 403},
		{"plan approval denied", "POST", testToken, "", "", `{"kind":"approve_plan"}`, 403},
		{"completion denied", "POST", testToken, "", "", `{"kind":"complete"}`, 403},
		{"revision denied", "POST", testToken, "", "", `{"kind":"native_return","text":"replace scope"}`, 400},
		{"decision denied", "POST", testToken, "", "", `{"kind":"native_return","decisions":{"R1":"included"}}`, 400},
		{"unknown field denied", "POST", testToken, "", "", `{"kind":"native_return","bypass":true}`, 400},
		{"trailing object denied", "POST", testToken, "", "", `{"kind":"native_return"}{}`, 400},
		{"handoff permitted", "POST", testToken, "", "", `{"kind":"native_return","hash":"handoff-1","rationale":"Sessions stopped; review the fix"}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := "/api/native/tasks/task-1"
			if tc.method == "POST" {
				path += "/actions"
			}
			r := httptest.NewRequest(tc.method, "http://127.0.0.1:8747"+path, strings.NewReader(tc.body))
			if tc.token != "" {
				r.Header.Set("Authorization", "Bearer "+tc.token)
			}
			r.Header.Set("Origin", tc.origin)
			r.Header.Set("Sec-Fetch-Site", tc.fetch)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("status %d, want %d: %s", w.Code, tc.want, w.Body.String())
			}
		})
	}
	if len(f.actions) != 1 || f.actions[0].Kind != "native_return" || f.actions[0].Hash != "handoff-1" {
		t.Fatalf("unexpected dispatched actions: %#v", f.actions)
	}
	b := newBrowser(t, f)
	w := b.request("GET", "/api/native/tasks/task-1", nil, "")
	if w.Code != http.StatusUnauthorized {
		t.Fatalf("browser cookie accessed native API: %d", w.Code)
	}
}

func TestNativeBrowserActionsKeepCSRFAndHandoffIdentity(t *testing.T) {
	f := fixture()
	f.detail.Task.State = model.NativeControl
	f.detail.Task.Native = &model.NativeHandoff{ID: "handoff-1", Provider: "codex"}
	b := newBrowser(t, f)
	values := url.Values{"kind": {"native_return"}, "hash": {"handoff-1"}, "rationale": {"Stopped native turns; review this candidate"}}
	w := b.request("POST", "/tasks/task-1/actions?tab=native", values, "http://127.0.0.1:8747")
	if w.Code != 403 || len(f.actions) != 0 {
		t.Fatal("native browser action bypassed CSRF")
	}
	values.Set("csrf", b.csrf)
	w = b.request("POST", "/tasks/task-1/actions?tab=native", values, "http://127.0.0.1:8747")
	if w.Code != 303 || len(f.actions) != 1 || f.actions[0].Hash != "handoff-1" {
		t.Fatalf("action failed: %d %s", w.Code, w.Body.String())
	}
}

func TestNativeScreenReflectsOwnershipAndPreparedFinalContext(t *testing.T) {
	f := fixture()
	f.detail.Task.Worktree = "/tmp/task-worktree"
	f.detail.Task.ApprovedPlanHash = f.detail.Task.PlanHash
	f.detail.Task.NativeFirst = true
	f.detail.Task.SnapshotHash = "candidate"
	f.detail.Task.Verification.SnapshotHash = "candidate"
	f.detail.Task.Verification.Recommendation = string(model.Ready)
	f.detail.Task.Reviews[len(f.detail.Task.Reviews)-1].SnapshotHash = "candidate"
	f.detail.Task.Checks[0].SnapshotHash = "candidate"
	f.detail.Task.Native = &model.NativeHandoff{ID: "handoff-1", Provider: "codex", SessionID: "00112233-4455-6677-8899-aabbccddeeff", OpenURL: "codex://threads/00112233-4455-6677-8899-aabbccddeeff", ContextPath: "/tmp/context.md", Prompt: "Read current context", ResumeCommand: "codex resume session"}
	for _, tc := range []struct {
		state        model.State
		final        bool
		want, absent string
	}{
		{model.Pausing, false, "Waiting for the active process to stop", "Open saved chat in Codex"},
		{model.NativeControl, false, "Return for checks &amp; review", "Stop task"},
		{model.PeerReview, false, "The app has this review cycle", "Open saved chat in Codex"},
		{model.Ready, false, "Prepare return to Codex", "Open saved chat in Codex"},
		{model.Ready, true, "Open saved chat in Codex", "Return for checks &amp; review"},
	} {
		t.Run(string(tc.state)+tc.want, func(t *testing.T) {
			f.detail.Task.State = tc.state
			f.detail.Task.Native.FinalPreparedAt = time.Time{}
			if tc.final {
				f.detail.Task.Native.FinalPreparedAt = time.Now()
			}
			b := newBrowser(t, f)
			w := b.request("GET", "/tasks/task-1?tab=native", nil, "")
			body := w.Body.String()
			if w.Code != 200 || !strings.Contains(body, tc.want) || strings.Contains(body, tc.absent) {
				t.Fatalf("incorrect native screen: status %d want %q absent %q\n%s", w.Code, tc.want, tc.absent, body)
			}
		})
	}
	f.detail.Task.State = model.NativeControl
	f.detail.Task.Native.OpenURL = "javascript:alert(1)"
	b := newBrowser(t, f)
	w := b.request("GET", "/tasks/task-1?tab=native", nil, "")
	if strings.Contains(w.Body.String(), "javascript:") || strings.Contains(w.Body.String(), "Open saved chat in Codex") {
		t.Fatal("unsafe native URI rendered")
	}
	if missionProvider(f.detail.Task, "codex").Active {
		t.Fatal("native session incorrectly shown as observed active run")
	}
}

func TestNewDashboardTasksUseNativeImplementation(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	w := b.request("POST", "/tasks", url.Values{"csrf": {b.csrf}, "title": {"Build it"}, "description": {"Requested outcome"}, "repository_id": {"repo-1"}, "implementer": {"codex"}, "priority": {"2"}}, "http://127.0.0.1:8747")
	if w.Code != 303 || len(f.created) != 1 || !f.created[0].NativeFirst {
		t.Fatalf("new task did not select native implementation: %d %#v", w.Code, f.created)
	}
}

func TestUnboundFinalEvidenceCannotOfferPreparedNativeLink(t *testing.T) {
	f := fixture()
	f.detail.Task.State = model.Ready
	f.detail.Task.NativeFirst = true
	f.detail.Task.Worktree = "/tmp/worktree"
	f.detail.Task.ApprovedPlanHash = f.detail.Task.PlanHash
	f.detail.Task.Native = &model.NativeHandoff{ID: "old-handoff", Provider: "codex", FinalPreparedAt: time.Now(), OpenURL: "codex://threads/00112233-4455-6677-8899-aabbccddeeff"}
	b := newBrowser(t, f)
	w := b.request("GET", "/tasks/task-1?tab=native", nil, "")
	body := w.Body.String()
	if w.Code != 200 || !strings.Contains(body, "review evidence needs renewal") || strings.Contains(body, "Open saved chat in Codex") || strings.Contains(body, "Review cycle complete") {
		t.Fatalf("unbound evidence presented as a final handoff: %d %s", w.Code, body)
	}
}
