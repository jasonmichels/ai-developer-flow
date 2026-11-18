package web

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"developeragent/internal/model"
)

const testToken = "test-dashboard-token-at-least-16-characters"

type fakeService struct {
	tasks                                     []model.Task
	detail                                    model.TaskDetail
	repos                                     []model.Repository
	settings                                  model.Settings
	actions                                   []model.Action
	created                                   []model.NewTask
	configured                                int
	createError, actionError, repositoryError error
	capabilityCalls                           int
}

func (f *fakeService) ListTasks() ([]model.Task, error) { return f.tasks, nil }
func (f *fakeService) GetTask(id string) (model.TaskDetail, error) {
	if id != f.detail.Task.ID {
		return model.TaskDetail{}, fmt.Errorf("task does not exist")
	}
	return f.detail, nil
}
func (f *fakeService) CreateTask(n model.NewTask) (model.Task, error) {
	f.created = append(f.created, n)
	return model.Task{ID: "new-task", Title: n.Title}, f.createError
}
func (f *fakeService) Act(_ string, a model.Action) (model.Task, error) {
	f.actions = append(f.actions, a)
	return f.detail.Task, f.actionError
}
func (f *fakeService) ListRepositories() ([]model.Repository, error) { return f.repos, nil }
func (f *fakeService) AddRepository(r model.Repository) (model.Repository, error) {
	if f.repositoryError != nil {
		return r, f.repositoryError
	}
	f.repos = append(f.repos, r)
	return r, nil
}
func (f *fakeService) Settings() (model.Settings, error) { return f.settings, nil }
func (f *fakeService) Configure(v model.Settings) error  { f.settings = v; f.configured++; return nil }
func (f *fakeService) Capabilities(context.Context) []model.Capability {
	f.capabilityCalls++
	return []model.Capability{{Provider: "codex", Available: true, Version: "test version"}, {Provider: "claude", Detail: "Not installed"}}
}

func fixture() *fakeService {
	now := time.Now()
	req := model.Requirement{ID: "R1", Text: "Preserve explicit approval gates", Evidence: "Stated", Classification: "READY", Source: "Ticket §1", Impact: "High", Acceptance: []string{"No implementation before scope and plan approval"}}
	task := model.Task{ID: "task-1", Title: "Implement review workflow", RepositoryID: "repo-1", Implementer: "codex", Reviewer: "claude", State: model.AwaitingScope, Reason: "Review and approve the proposed scope.", Description: "<script>alert('ticket')</script>", Revision: 3, CreatedAt: now, UpdatedAt: now, RequirementsHash: "req-hash", PlanHash: "plan-hash", ScopeHash: "scope-hash", Requirements: &model.Requirements{Gate: "READY TO PLAN", Outcome: "Reduce manual copying", Items: []model.Requirement{req}, Simplifications: []string{"Use one Go application"}, Markdown: "Raw report"}, Scope: &model.Scope{Decisions: map[string]string{"R1": "included"}}, Plan: &model.Plan{Summary: "Use durable transitions", Markdown: "Plan details", Files: []string{"internal/workflow/workflow.go"}, Acceptance: []model.AcceptanceMapping{{RequirementID: "R1", CheckNames: []string{"tests"}, Method: "Integration test"}}}, Reviews: []model.Review{{Round: 1, Reviewer: "claude", Summary: "One material finding", Findings: []model.Finding{{ID: "F1", Severity: "high", Title: "Gate bypass", File: "workflow.go", Line: 12, Status: "open", Evidence: "Missing hash validation", Impact: "Stale approval", Remedy: "Bind to artifact"}}}}, Fixes: []model.FixResponse{{Summary: "Fixed validation", Responses: []model.Finding{{ID: "F1", Status: "fixed", Response: "Added validation"}}}}, Verification: &model.Verification{Recommendation: "READY", Summary: "Coverage verified", Criteria: []model.Criterion{{RequirementID: "R1", Status: "verified", Evidence: "Executed tests", CheckNames: []string{"tests"}}}}, Checks: []model.Check{{Name: "tests", Argv: []string{"go", "test", "./..."}, ExitCode: 0, StartedAt: now, DurationMS: 20, Stdout: "pass"}}, Runs: []model.Run{{Provider: "codex", Role: "requirements", Version: "fixture", StartedAt: now, ExitCode: 0}}, DraftComment: "Please clarify scope.", CommentHash: "comment-hash", Diff: "diff --git a/a.go b/a.go", ChangedFiles: []string{"a.go"}}
	repo := model.Repository{ID: "repo-1", Name: "Application", Path: "/tmp/fixture", BaseBranch: "main", Checks: []model.Command{{Name: "tests", Argv: []string{"go", "test", "./..."}}}}
	return &fakeService{tasks: []model.Task{task}, detail: model.TaskDetail{Task: task, Repository: repo, Events: []model.Event{{TaskID: task.ID, At: now, Actor: "workflow", From: model.Intake, To: model.AwaitingScope, Message: "Analysis complete"}}, Decisions: []model.Decision{{Kind: "scope", Actor: "human", At: now, ArtifactHash: "artifact", Rationale: "Reviewed"}}, Artifacts: []model.Artifact{{Kind: "source", Content: "<script>alert('artifact')</script>", Hash: "artifact", CreatedAt: now}}}, repos: []model.Repository{repo}, settings: model.DefaultSettings()}
}

var csrfRE = regexp.MustCompile(`name="csrf" value="([^"]+)"`)

type browser struct {
	h       http.Handler
	cookies []*http.Cookie
	csrf    string
}

func newBrowser(t *testing.T, f *fakeService) *browser {
	t.Helper()
	h, err := New(f, testToken)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{h: h}
	page := b.request("GET", "/login", nil, "")
	if page.Code != 200 {
		t.Fatalf("login page: %d %s", page.Code, page.Body.String())
	}
	match := csrfRE.FindStringSubmatch(page.Body.String())
	if len(match) != 2 {
		t.Fatal("login CSRF input missing")
	}
	b.cookies = page.Result().Cookies()
	login := b.request("POST", "/login", url.Values{"csrf": {match[1]}, "token": {testToken}}, "http://127.0.0.1:8747")
	if login.Code != http.StatusSeeOther {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	b.cookies = login.Result().Cookies()
	home := b.request("GET", "/", nil, "")
	if home.Code != 200 {
		t.Fatalf("home: %d %s", home.Code, home.Body.String())
	}
	match = csrfRE.FindStringSubmatch(home.Body.String())
	if len(match) != 2 {
		t.Fatal("session CSRF input missing")
	}
	b.csrf = match[1]
	return b
}

func (b *browser) request(method, path string, values url.Values, origin string) *httptest.ResponseRecorder {
	body := ""
	if values != nil {
		body = values.Encode()
	}
	r := httptest.NewRequest(method, "http://127.0.0.1:8747"+path, strings.NewReader(body))
	if values != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.h.ServeHTTP(w, r)
	return w
}

func TestLoginSurvivesImplicitFaviconAndAnotherTab(t *testing.T) {
	h, err := New(fixture(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	jar, _ := cookiejar.New(nil)
	client := &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	loadLogin := func() string {
		t.Helper()
		response, err := client.Get(server.URL + "/login")
		if err != nil {
			t.Fatal(err)
		}
		defer response.Body.Close()
		body, err := io.ReadAll(response.Body)
		if err != nil || response.StatusCode != http.StatusOK {
			t.Fatalf("login page: status %d, %v", response.StatusCode, err)
		}
		match := csrfRE.FindStringSubmatch(string(body))
		if len(match) != 2 {
			t.Fatal("login form has no CSRF token")
		}
		return match[1]
	}
	first := loadLogin()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		req, _ := http.NewRequest(method, server.URL+"/favicon.ico", nil)
		response, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNoContent || response.Header.Get("Location") != "" || len(response.Cookies()) != 0 {
			t.Fatalf("implicit icon request changed login state: status=%d headers=%v", response.StatusCode, response.Header)
		}
	}
	if second := loadLogin(); second != first {
		t.Fatal("another login tab invalidated the first tab's token")
	}
	values := url.Values{"csrf": {first}, "token": {testToken}}
	req, _ := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader(values.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", server.URL)
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusSeeOther || response.Header.Get("Location") != "/" {
		body, _ := io.ReadAll(response.Body)
		t.Fatalf("original login form failed after browser background requests: %d %s", response.StatusCode, body)
	}
}

func TestLoginReplacesMalformedOrExpiredCookie(t *testing.T) {
	for _, value := range []string{"", "old-short-token", strings.Repeat("g", 64), strings.Repeat("a", 63)} {
		t.Run(value, func(t *testing.T) {
			h, err := New(fixture(), testToken)
			if err != nil {
				t.Fatal(err)
			}
			r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:8747/login", nil)
			if value != "" {
				r.AddCookie(&http.Cookie{Name: "engineer_login_csrf", Value: value})
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			match := csrfRE.FindStringSubmatch(w.Body.String())
			if w.Code != http.StatusOK || len(match) != 2 || len(match[1]) != 64 || match[1] == value {
				t.Fatalf("invalid/absent cookie was not replaced: %d", w.Code)
			}
			cookies := w.Result().Cookies()
			if len(cookies) != 1 || cookies[0].Value != match[1] || cookies[0].MaxAge != 600 {
				t.Fatal("fresh cookie and rendered form disagree")
			}
		})
	}
}

func TestAllScreensRenderAndEscapeUntrustedContent(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	for _, path := range []string{"/", "/settings", "/tasks/task-1", "/tasks/task-1?tab=requirements", "/tasks/task-1?tab=plan", "/tasks/task-1?tab=reviews", "/tasks/task-1?tab=results", "/tasks/task-1?tab=timeline"} {
		t.Run(path, func(t *testing.T) {
			w := b.request("GET", path, nil, "")
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body.String())
			}
			if strings.Contains(w.Body.String(), "<script>alert(") {
				t.Fatal("untrusted content rendered as executable HTML")
			}
			if !strings.Contains(w.Header().Get("Content-Security-Policy"), "frame-ancestors 'none'") {
				t.Fatal("missing CSP")
			}
			if w.Header().Get("Referrer-Policy") != "same-origin" {
				t.Fatal("same-origin form submissions must retain their Origin header")
			}
		})
	}
	if len(f.actions) != 0 {
		t.Fatal("viewing pages performed a mutation")
	}
	w := b.request("GET", "/tasks/task-1", nil, "")
	if !strings.Contains(w.Body.String(), "&lt;script&gt;") {
		t.Fatal("escaped original ticket should remain visible")
	}
}

func TestAuthenticationHostOriginAndCSRFBoundaries(t *testing.T) {
	f := fixture()
	h, err := New(f, testToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		host, path string
		want       int
	}{{"evil.example", "/", 403}, {"127.0.0.1:8747.evil.example", "/", 403}, {"127.0.0.1:8747", "/", 303}, {"localhost:8747", "/api/revision", 401}} {
		r := httptest.NewRequest("GET", "http://127.0.0.1:8747"+tc.path, nil)
		r.Host = tc.host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Errorf("%s%s = %d want %d", tc.host, tc.path, w.Code, tc.want)
		}
	}
	b := newBrowser(t, f)
	for _, tc := range []struct{ origin, csrf string }{{"http://evil.example", b.csrf}, {"http://127.0.0.1:7777", b.csrf}, {"", b.csrf}, {"http://127.0.0.1:8747", "wrong"}, {"http://127.0.0.1:8747", ""}} {
		w := b.request("POST", "/tasks/task-1/actions", url.Values{"kind": {"approve_plan"}, "hash": {"plan-hash"}, "csrf": {tc.csrf}}, tc.origin)
		if w.Code != 403 {
			t.Errorf("origin=%q csrf=%q got %d", tc.origin, tc.csrf, w.Code)
		}
	}
	if len(f.actions) != 0 {
		t.Fatal("rejected request called workflow")
	}
	for _, c := range b.cookies {
		if c.Name == "engineer_session" && (!c.HttpOnly || c.SameSite != http.SameSiteStrictMode) {
			t.Fatal("insecure session cookie")
		}
	}
}

func TestExplicitHashBoundScopeAndPostActions(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	w := b.request("POST", "/tasks/task-1/actions?tab=requirements", url.Values{"csrf": {b.csrf}, "kind": {"approve_scope"}, "hash": {"req-hash"}, "decision:R1": {"included"}, "decision:injected": {"included"}, "rationale": {"Business scope confirmed"}}, "http://127.0.0.1:8747")
	if w.Code != 303 {
		t.Fatalf("approve: %d %s", w.Code, w.Body.String())
	}
	if len(f.actions) != 1 || f.actions[0].Hash != "req-hash" || f.actions[0].Decisions["R1"] != "included" || len(f.actions[0].Decisions) != 1 {
		t.Fatalf("wrong action %#v", f.actions)
	}
	if w.Header().Get("Location") != "/tasks/task-1?tab=requirements" {
		t.Fatalf("lost tab: %s", w.Header().Get("Location"))
	}
	w = b.request("POST", "/tasks/task-1/actions?tab=requirements", url.Values{"csrf": {b.csrf}, "kind": {"post_comment"}, "hash": {"comment-hash"}}, "http://127.0.0.1:8747")
	if w.Code != 303 || len(f.actions) != 2 || f.actions[1].Kind != "post_comment" || f.actions[1].Hash != "comment-hash" {
		t.Fatal("explicit post was not passed intact")
	}
}

func TestMergeRequestDraftIsCopyOnlyEscapedText(t *testing.T) {
	f := fixture()
	f.detail.Task.MRDraft = "# Handoff\n<script>draft text is untrusted</script>"
	b := newBrowser(t, f)
	w := b.request("GET", "/tasks/task-1?tab=results", nil, "")
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), `id="mr-draft"`) || !strings.Contains(w.Body.String(), `data-copy="mr-draft"`) {
		t.Fatal("copy-ready MR draft panel missing")
	}
	if strings.Contains(w.Body.String(), "<script>draft text") || !strings.Contains(w.Body.String(), "&lt;script&gt;draft text") {
		t.Fatal("MR draft was not escaped as untrusted text")
	}
	if len(f.actions) != 0 || strings.Contains(w.Body.String(), `name="kind" value="create_mr"`) {
		t.Fatal("viewing/copying the MR draft exposed a remote mutation")
	}
}

func TestTaskCreationAndSettingsForms(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	w := b.request("POST", "/tasks", url.Values{"csrf": {b.csrf}, "title": {"Fix totals"}, "repository_id": {"repo-1"}, "implementer": {"claude"}, "priority": {"1"}, "description": {"Round consistently"}}, "http://127.0.0.1:8747")
	if w.Code != 303 || len(f.created) != 1 || f.created[0].Implementer != "claude" || f.created[0].Priority != 1 {
		t.Fatalf("creation failed %d %#v", w.Code, f.created)
	}
	w = b.request("POST", "/settings", url.Values{"csrf": {b.csrf}, "codex_path": {"/bin/codex"}, "claude_path": {"/bin/claude"}, "gitlab_url": {"https://gitlab.com"}, "gitlab_token_env": {"GITLAB_TOKEN"}, "max_rounds": {"3"}, "timeout_seconds": {"900"}, "max_output_bytes": {"2097152"}, "concurrency": {"1"}, "retention_days": {"30"}, "allow_gitlab_post": {"on"}}, "http://127.0.0.1:8747")
	if w.Code != 303 || f.configured != 1 || !f.settings.AllowGitLabPost {
		t.Fatalf("configure failed %d %s", w.Code, w.Body.String())
	}
	w = b.request("POST", "/repositories", url.Values{"csrf": {b.csrf}, "name": {"Fixture"}, "path": {"/tmp/fixture"}, "base_branch": {"main"}, "checks": {`[{"name":"tests","argv":["go","test","./..."]}]`}}, "http://127.0.0.1:8747")
	if w.Code != 303 || len(f.repos) != 2 || len(f.repos[1].Checks) != 1 {
		t.Fatalf("repo add failed %d", w.Code)
	}
}

func TestReadinessFormsAndSessionRevocation(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	f.detail.Task.State = model.AwaitingPlan
	f.detail.Task.Plan.ScopeHash = f.detail.Task.ScopeHash
	w := b.request("GET", "/tasks/task-1?tab=plan", nil, "")
	if !strings.Contains(w.Body.String(), "Approve plan &amp; start") {
		t.Fatal("plan approval missing")
	}
	f.detail.Task.State = model.Ready
	w = b.request("GET", "/tasks/task-1?tab=results", nil, "")
	if !strings.Contains(w.Body.String(), "Mark human review complete") {
		t.Fatal("human handoff missing")
	}
	w = b.request("POST", "/logout", url.Values{"csrf": {b.csrf}}, "http://127.0.0.1:8747")
	if w.Code != 303 {
		t.Fatal("logout failed")
	}
	w = b.request("GET", "/api/revision", nil, "")
	if w.Code != 401 {
		t.Fatal("revoked session still authorized")
	}
}

func TestRevisionAndAssets(t *testing.T) {
	f := fixture()
	b := newBrowser(t, f)
	w := b.request("GET", "/api/revision?task=task-1", nil, "")
	if w.Code != 200 || !strings.Contains(w.Body.String(), `"revision":"3"`) {
		t.Fatalf("revision %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/assets/app.css", "/assets/app.js"} {
		w = b.request("GET", path, nil, "")
		if w.Code != 200 || w.Body.Len() < 100 {
			t.Fatalf("asset %s failed", path)
		}
	}
}

func TestLoginCannotSkipCSRF(t *testing.T) {
	f := fixture()
	h, err := New(f, testToken)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{h: h}
	w := b.request("POST", "/login", url.Values{"token": {testToken}}, "http://127.0.0.1:8747")
	if w.Code != 403 {
		t.Fatalf("login bypassed CSRF: %d", w.Code)
	}
	if _, err := New(f, "short"); err == nil {
		t.Fatal("weak operator token accepted")
	}
}

func TestLoginReferrerPolicyPreservesStrictOriginForms(t *testing.T) {
	h, err := New(fixture(), testToken)
	if err != nil {
		t.Fatal(err)
	}
	b := &browser{h: h}
	w := b.request("GET", "/login", nil, "")
	if w.Header().Get("Referrer-Policy") != "same-origin" {
		t.Fatal("login policy would suppress browser Origin on POST")
	}
	if !strings.Contains(w.Body.String(), `method="post" action="/login"`) || !csrfRE.MatchString(w.Body.String()) {
		t.Fatal("same-origin CSRF-protected login form missing")
	}
	w = b.request("POST", "/login", url.Values{"token": {testToken}}, "null")
	if w.Code != http.StatusForbidden {
		t.Fatal("opaque origin accepted")
	}
	b = newBrowser(t, fixture())
	w = b.request("GET", "/", nil, "")
	if !regexp.MustCompile(`<option value="3"[^>]*>High</option>`).MatchString(w.Body.String()) || !regexp.MustCompile(`<option value="1"[^>]*>Low</option>`).MatchString(w.Body.String()) {
		t.Fatal("priority labels must match descending scheduler")
	}
}
