// Package web serves the local human control surface. Models cannot call an
// approval endpoint without the authenticated browser's session and CSRF token.
package web

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"developeragent/internal/model"
)

//go:embed templates/*.html assets/*
var files embed.FS

type Service interface {
	ListTasks() ([]model.Task, error)
	GetTask(string) (model.TaskDetail, error)
	CreateTask(model.NewTask) (model.Task, error)
	Act(string, model.Action) (model.Task, error)
	ListRepositories() ([]model.Repository, error)
	AddRepository(model.Repository) (model.Repository, error)
	Settings() (model.Settings, error)
	Configure(model.Settings) error
	Capabilities(context.Context) []model.Capability
}

type session struct {
	CSRF    string
	Expires time.Time
}

type Server struct {
	service       Service
	token         [32]byte
	templates     *template.Template
	assets        http.Handler
	mu            sync.Mutex
	sessions      map[string]session
	loginFailures int
	lastFailure   time.Time
}

type page struct {
	Title, View, Tab, CSRF, Error, Notice string
	Tasks                                 []model.Task
	Repositories                          []model.Repository
	Detail                                model.TaskDetail
	Settings                              model.Settings
	Capabilities                          []model.Capability
	CapabilitiesChecked                   bool
	Form                                  url.Values
	Running, Decisions, ReviewReady       int
	Revision                              string
}

// New requires an operator-supplied secret. The caller must bind the HTTP
// listener to loopback. Host/Origin validation here additionally prevents
// browser DNS rebinding and cross-origin state changes.
func New(service Service, token string) (http.Handler, error) {
	if service == nil || len(token) < 16 {
		return nil, errors.New("web: service and a login token of at least 16 characters are required")
	}
	funcs := template.FuncMap{
		"label": label,
		"tone":  tone,
		"short": short,
		"when": func(t time.Time) string {
			if t.IsZero() {
				return "—"
			}
			return t.Local().Format("Jan 2, 3:04 PM")
		},
		"duration": func(ms int64) string { return (time.Duration(ms) * time.Millisecond).Round(time.Millisecond).String() },
		"elapsed": func(t model.Task) string {
			if t.CreatedAt.IsZero() {
				return "—"
			}
			end := t.UpdatedAt
			if !terminal(t.State) {
				end = time.Now()
			}
			return end.Sub(t.CreatedAt).Round(time.Second).String()
		},
		"json":                 func(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) },
		"join":                 strings.Join,
		"decision":             needsDecision,
		"terminal":             terminal,
		"active":               active,
		"canRetry":             canRetry,
		"canRevise":            canRevise,
		"canDraft":             canDraft,
		"canClarify":           canClarify,
		"canAnswerQuestions":   canAnswerQuestions,
		"canCancel":            canCancel,
		"canApproveScope":      canApproveScope,
		"canApprovePlan":       canApprovePlan,
		"canPost":              canPost,
		"progress":             progress,
		"nextStep":             nextStep,
		"taskBucket":           taskBucket,
		"runOutcome":           runOutcome,
		"runTone":              runTone,
		"formValue":            formValue,
		"missionMap":           missionMap,
		"missionSummary":       missionSummary,
		"taskEvidence":         taskEvidence,
		"missionProvider":      missionProvider,
		"missionStageKey":      missionStageKey,
		"taskStageLink":        taskStageLink,
		"canTakeControl":       canTakeControl,
		"nativeHeld":           nativeHeld,
		"nativeURL":            nativeURL,
		"nativePhase":          nativePhase,
		"currentFinalEvidence": currentFinalEvidence,
		"eqstate":              func(s model.State, target string) bool { return string(s) == target },
		"scopeDecision": func(scope *model.Scope, id string) string {
			if scope == nil {
				return ""
			}
			return label(scope.Decisions[id])
		},
	}
	tmpl, err := template.New("pages").Funcs(funcs).ParseFS(files, "templates/*.html")
	if err != nil {
		return nil, err
	}
	assets, err := fs.Sub(files, "assets")
	if err != nil {
		return nil, err
	}
	return &Server{service: service, token: sha256.Sum256([]byte(token)), templates: tmpl, assets: http.StripPrefix("/assets/", http.FileServer(http.FS(assets))), sessions: make(map[string]session)}, nil
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("X-Frame-Options", "DENY")
	w.Header().Set("Referrer-Policy", "same-origin")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; form-action 'self'; base-uri 'none'")
	w.Header().Set("Cache-Control", "no-store")
	if !loopbackHost(r.Host) {
		http.Error(w, "Local access only: use 127.0.0.1 or localhost.", http.StatusForbidden)
		return
	}
	if r.Method != "GET" && r.Method != "HEAD" && r.Method != "POST" {
		w.Header().Set("Allow", "GET, HEAD, POST")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	// Native tools use a deliberately narrow bearer API. Browser session
	// authentication and approval forms remain behind their own CSRF boundary.
	if strings.HasPrefix(r.URL.Path, "/api/native/") {
		s.nativeAPI(w, r)
		return
	}
	if r.Method == "POST" {
		if !sameOrigin(r) {
			http.Error(w, "This action must come from this dashboard.", http.StatusForbidden)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2<<20)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Invalid or oversized form", http.StatusBadRequest)
			return
		}
	}
	if strings.HasPrefix(r.URL.Path, "/assets/") && r.Method != "POST" {
		s.assets.ServeHTTP(w, r)
		return
	}
	// Browsers request this implicitly while rendering the login page. It must
	// not redirect to /login and replace that page's pre-authentication cookie.
	if r.URL.Path == "/favicon.ico" && (r.Method == "GET" || r.Method == "HEAD") {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.URL.Path == "/health" && r.Method == "GET" {
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(`{"status":"ok"}`))
		return
	}
	if r.URL.Path == "/login" {
		s.login(w, r)
		return
	}
	sess, ok := s.session(r)
	if !ok {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.Error(w, "Authentication required", http.StatusUnauthorized)
		} else {
			http.Redirect(w, r, "/login", http.StatusSeeOther)
		}
		return
	}
	if r.Method == "POST" && !sameSecret(r.FormValue("csrf"), sess.CSRF) {
		http.Error(w, "Expired or invalid form. Reload the dashboard before trying again.", http.StatusForbidden)
		return
	}
	if r.URL.Path == "/logout" && r.Method == "POST" {
		if c, err := r.Cookie("engineer_session"); err == nil {
			s.mu.Lock()
			delete(s.sessions, c.Value)
			s.mu.Unlock()
		}
		http.SetCookie(w, &http.Cookie{Name: "engineer_session", Value: "", Path: "/", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		http.Redirect(w, r, "/login", http.StatusSeeOther)
		return
	}
	if r.URL.Path == "/api/revision" && r.Method == "GET" {
		s.revision(w, r)
		return
	}
	if r.URL.Path == "/" && r.Method == "GET" {
		s.queue(w, r, sess, "")
		return
	}
	if r.URL.Path == "/tasks" && r.Method == "POST" {
		s.create(w, r, sess)
		return
	}
	if r.URL.Path == "/settings" {
		s.settings(w, r, sess)
		return
	}
	if r.URL.Path == "/repositories" && r.Method == "POST" {
		s.repository(w, r, sess)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/tasks/") {
		s.task(w, r, sess)
		return
	}
	http.NotFound(w, r)
}

func loopbackHost(hostport string) bool {
	host := hostport
	if h, p, err := net.SplitHostPort(hostport); err == nil {
		port, err := strconv.Atoi(p)
		if err != nil || port < 1 || port > 65535 {
			return false
		}
		host = h
	} else if strings.Contains(hostport, ":") && hostport != "[::1]" {
		return false
	}
	host = strings.Trim(host, "[]")
	return host == "localhost" || host == "127.0.0.1" || host == "::1"
}

func sameOrigin(r *http.Request) bool {
	u, err := url.Parse(r.Header.Get("Origin"))
	if err != nil || u.Host == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return u.Scheme == scheme && strings.EqualFold(u.Host, r.Host)
}

func randomToken() (string, error) {
	var b [32]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
func sameSecret(a, b string) bool {
	return len(a) > 0 && subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

func (s *Server) session(r *http.Request) (session, bool) {
	c, err := r.Cookie("engineer_session")
	if err != nil {
		return session{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.sessions[c.Value]
	if !ok || time.Now().After(v.Expires) {
		delete(s.sessions, c.Value)
		return session{}, false
	}
	return v, true
}

func (s *Server) login(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" {
		c, err := r.Cookie("engineer_login_csrf")
		if err != nil || !sameSecret(r.FormValue("csrf"), c.Value) {
			http.Error(w, "Reload the sign-in page before trying again.", http.StatusForbidden)
			return
		}
		s.mu.Lock()
		locked := s.loginFailures >= 8 && time.Since(s.lastFailure) < time.Minute
		s.mu.Unlock()
		if locked {
			w.Header().Set("Retry-After", "60")
			http.Error(w, "Too many attempts. Try again in one minute.", http.StatusTooManyRequests)
			return
		}
		candidate := sha256.Sum256([]byte(r.FormValue("token")))
		if subtle.ConstantTimeCompare(candidate[:], s.token[:]) != 1 {
			s.mu.Lock()
			if time.Since(s.lastFailure) > time.Minute {
				s.loginFailures = 0
			}
			s.loginFailures++
			s.lastFailure = time.Now()
			s.mu.Unlock()
			s.render(w, http.StatusUnauthorized, page{View: "login", Title: "Sign in", CSRF: c.Value, Error: "That access token was not recognized."})
			return
		}
		id, err := randomToken()
		if err != nil {
			http.Error(w, "Unable to establish session", 500)
			return
		}
		csrf, err := randomToken()
		if err != nil {
			http.Error(w, "Unable to establish session", 500)
			return
		}
		s.mu.Lock()
		s.loginFailures = 0
		for key, value := range s.sessions {
			if time.Now().After(value.Expires) {
				delete(s.sessions, key)
			}
		}
		s.sessions[id] = session{CSRF: csrf, Expires: time.Now().Add(12 * time.Hour)}
		s.mu.Unlock()
		http.SetCookie(w, &http.Cookie{Name: "engineer_session", Value: id, Path: "/", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: 12 * 3600})
		http.SetCookie(w, &http.Cookie{Name: "engineer_login_csrf", Value: "", Path: "/login", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
		http.Redirect(w, r, "/", http.StatusSeeOther)
		return
	}
	// Reuse a well-formed browser token across login tabs/refreshes. Rotating on
	// every GET invalidates earlier rendered forms; expired cookies are omitted
	// by the browser and therefore receive a fresh token here.
	csrf := ""
	if c, err := r.Cookie("engineer_login_csrf"); err == nil && len(c.Value) == 64 {
		if _, err := hex.DecodeString(c.Value); err == nil {
			csrf = c.Value
		}
	}
	if csrf == "" {
		var err error
		csrf, err = randomToken()
		if err != nil {
			http.Error(w, "Unable to establish session", 500)
			return
		}
	}
	http.SetCookie(w, &http.Cookie{Name: "engineer_login_csrf", Value: csrf, Path: "/login", HttpOnly: true, Secure: r.TLS != nil, SameSite: http.SameSiteStrictMode, MaxAge: 600})
	s.render(w, 200, page{View: "login", Title: "Sign in", CSRF: csrf})
}

func (s *Server) render(w http.ResponseWriter, status int, p page) {
	// Navigation can discover tasks from any authenticated page. The queue
	// already loaded its list; a failed optional lookup must not hide a page.
	if p.View != "login" && p.View != "queue" && p.CSRF != "" && p.Tasks == nil {
		if tasks, err := s.service.ListTasks(); err == nil {
			p.Tasks = tasks
		}
	}
	var out bytes.Buffer
	if err := s.templates.ExecuteTemplate(&out, "layout", p); err != nil {
		http.Error(w, "Unable to render dashboard", 500)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	w.Write(out.Bytes())
}

func (s *Server) queue(w http.ResponseWriter, r *http.Request, sess session, problem string) {
	tasks, err := s.service.ListTasks()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	repos, err := s.service.ListRepositories()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	p := page{View: "queue", Title: "Mission control", CSRF: sess.CSRF, Tasks: tasks, Repositories: repos, Error: problem, Revision: queueRevision(tasks)}
	for _, t := range tasks {
		if needsDecision(t.State) {
			p.Decisions++
		}
		if t.State == model.Ready {
			p.ReviewReady++
		}
		if active(t.State) {
			p.Running++
		}
	}
	status := 200
	if problem != "" {
		status = 400
		p.Form = r.PostForm
	}
	s.render(w, status, p)
}

func (s *Server) create(w http.ResponseWriter, r *http.Request, sess session) {
	priority, err := strconv.Atoi(r.FormValue("priority"))
	if err != nil {
		s.queue(w, r, sess, "Choose a valid priority.")
		return
	}
	t, err := s.service.CreateTask(model.NewTask{Title: strings.TrimSpace(r.FormValue("title")), Source: strings.TrimSpace(r.FormValue("source")), Description: r.FormValue("description"), RepositoryID: r.FormValue("repository_id"), Implementer: r.FormValue("implementer"), Priority: priority, NativeFirst: true})
	if err != nil {
		s.queue(w, r, sess, err.Error())
		return
	}
	http.Redirect(w, r, "/tasks/"+url.PathEscape(t.ID), http.StatusSeeOther)
}

func (s *Server) task(w http.ResponseWriter, r *http.Request, sess session) {
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/tasks/"), "/")
	if len(parts) > 2 || parts[0] == "" {
		http.NotFound(w, r)
		return
	}
	id := parts[0]
	detail, err := s.service.GetTask(id)
	if err != nil {
		s.error(w, sess, err)
		return
	}
	settings, err := s.service.Settings()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	tab := r.URL.Query().Get("tab")
	if tab == "" {
		tab = "overview"
	}
	switch tab {
	case "overview", "requirements", "plan", "native", "reviews", "results", "timeline":
	default:
		http.NotFound(w, r)
		return
	}
	if r.Method == "POST" {
		if len(parts) != 2 || parts[1] != "actions" {
			http.NotFound(w, r)
			return
		}
		kind := r.FormValue("kind")
		switch kind {
		case "analyze", "answer_questions", "approve_scope", "approve_plan", "request_changes", "retry", "cancel", "complete", "draft_questions", "post_comment", "refresh_ticket", "native_takeover", "native_prepare", "native_return", "native_finish":
		default:
			http.Error(w, "Unknown action", 400)
			return
		}
		a := model.Action{Kind: kind, Hash: r.FormValue("hash"), Rationale: r.FormValue("rationale"), Text: r.FormValue("text"), Provider: r.FormValue("provider"), Decisions: make(map[string]string)}
		if kind == "answer_questions" {
			tab = "requirements"
			a.Revision, _ = strconv.Atoi(r.PostForm.Get("revision"))
			if detail.Task.Requirements != nil {
				for i := range detail.Task.Requirements.ClarificationPrompts() {
					a.Answers = append(a.Answers, r.PostForm.Get("answer:"+strconv.Itoa(i)))
				}
			}
		}
		if detail.Task.Requirements != nil {
			for _, req := range detail.Task.Requirements.Items {
				a.Decisions[req.ID] = r.FormValue("decision:" + req.ID)
			}
		}
		_, err = s.service.Act(id, a)
		if err != nil {
			// Failed handoff preparation may still invalidate a stale prepared
			// marker. Render current ownership instead of the submitted snapshot.
			if current, readErr := s.service.GetTask(id); readErr == nil {
				detail = current
			}
			s.render(w, 400, page{View: "task", Title: detail.Task.Title, Tab: tab, CSRF: sess.CSRF, Detail: detail, Settings: settings, Form: r.PostForm, Error: err.Error(), Revision: strconv.Itoa(detail.Task.Revision)})
			return
		}
		location := "/tasks/" + url.PathEscape(id) + "?tab=" + url.QueryEscape(tab)
		if kind == "answer_questions" {
			location += "#task-content"
		}
		http.Redirect(w, r, location, http.StatusSeeOther)
		return
	}
	if len(parts) != 1 {
		http.NotFound(w, r)
		return
	}
	s.render(w, 200, page{View: "task", Title: detail.Task.Title, Tab: tab, CSRF: sess.CSRF, Detail: detail, Settings: settings, Revision: strconv.Itoa(detail.Task.Revision)})
}

func (s *Server) settings(w http.ResponseWriter, r *http.Request, sess session) {
	settings, err := s.service.Settings()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	p := page{View: "settings", Title: "Settings", CSRF: sess.CSRF, Settings: settings}
	if r.Method == "POST" {
		p.Form = r.PostForm
		p.Settings.CodexPath = strings.TrimSpace(r.FormValue("codex_path"))
		p.Settings.ClaudePath = strings.TrimSpace(r.FormValue("claude_path"))
		p.Settings.GitLabURL = strings.TrimSpace(r.FormValue("gitlab_url"))
		p.Settings.GitLabTokenEnv = strings.TrimSpace(r.FormValue("gitlab_token_env"))
		p.Settings.AllowGitLabPost = r.FormValue("allow_gitlab_post") == "on"
		ints := map[string]*int{"max_rounds": &p.Settings.MaxRounds, "timeout_seconds": &p.Settings.TimeoutSeconds, "max_output_bytes": &p.Settings.MaxOutputBytes, "concurrency": &p.Settings.Concurrency, "retention_days": &p.Settings.RetentionDays}
		for name, dst := range ints {
			n, e := strconv.Atoi(r.FormValue(name))
			if e != nil {
				p.Error = "Enter a valid number for " + strings.ReplaceAll(name, "_", " ") + "."
				break
			}
			*dst = n
		}
		if p.Error == "" {
			if err := s.service.Configure(p.Settings); err != nil {
				p.Error = err.Error()
			} else {
				http.Redirect(w, r, "/settings?saved=1", http.StatusSeeOther)
				return
			}
		}
	}
	if r.URL.Query().Get("saved") == "1" {
		p.Notice = "Settings saved. New runs will use this configuration."
	}
	p.Repositories, err = s.service.ListRepositories()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	p.Capabilities = s.service.Capabilities(ctx)
	p.CapabilitiesChecked = true
	status := 200
	if p.Error != "" {
		status = 400
	}
	s.render(w, status, p)
}

func (s *Server) repository(w http.ResponseWriter, r *http.Request, sess session) {
	var checks []model.Command
	if err := json.Unmarshal([]byte(r.FormValue("checks")), &checks); err != nil {
		s.repositoryError(w, r, sess, "Checks must be a JSON array, for example [{\"name\":\"tests\",\"argv\":[\"go\",\"test\",\"./...\"]}].")
		return
	}
	_, err := s.service.AddRepository(model.Repository{Name: strings.TrimSpace(r.FormValue("name")), Path: strings.TrimSpace(r.FormValue("path")), BaseBranch: strings.TrimSpace(r.FormValue("base_branch")), GitLabProject: strings.TrimSpace(r.FormValue("gitlab_project")), Checks: checks})
	if err != nil {
		s.repositoryError(w, r, sess, err.Error())
		return
	}
	http.Redirect(w, r, "/settings#repositories", http.StatusSeeOther)
}

// A rejected repository submission stays on the setup screen with its exact
// submitted fields. Provider probing is deliberately skipped on this error path
// so an invalid local path or command definition does not delay the correction.
func (s *Server) repositoryError(w http.ResponseWriter, r *http.Request, sess session, problem string) {
	settings, err := s.service.Settings()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	repos, err := s.service.ListRepositories()
	if err != nil {
		s.error(w, sess, err)
		return
	}
	s.render(w, http.StatusBadRequest, page{View: "settings", Title: "Settings", CSRF: sess.CSRF, Settings: settings, Repositories: repos, Form: r.PostForm, Error: problem})
}

func formValue(values url.Values, key, fallback string) string {
	if submitted, present := values[key]; present {
		if len(submitted) > 0 {
			return submitted[0]
		}
		return ""
	}
	return fallback
}

func (s *Server) error(w http.ResponseWriter, sess session, err error) {
	s.render(w, 400, page{Title: "Action needs attention", View: "error", CSRF: sess.CSRF, Error: err.Error()})
}

func (s *Server) revision(w http.ResponseWriter, r *http.Request) {
	var version string
	if id := r.URL.Query().Get("task"); id != "" {
		d, err := s.service.GetTask(id)
		if err != nil {
			http.Error(w, "Task unavailable", 404)
			return
		}
		version = strconv.Itoa(d.Task.Revision)
	} else {
		tasks, err := s.service.ListTasks()
		if err != nil {
			http.Error(w, "Queue unavailable", 500)
			return
		}
		version = queueRevision(tasks)
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"revision": version})
}

func queueRevision(tasks []model.Task) string {
	keys := make([]string, 0, len(tasks))
	for _, t := range tasks {
		keys = append(keys, fmt.Sprintf("%s:%d", t.ID, t.Revision))
	}
	sort.Strings(keys)
	sum := sha256.Sum256([]byte(strings.Join(keys, "|")))
	return hex.EncodeToString(sum[:])
}
func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}
func label(v any) string {
	return humanLabel(v)
}
func terminal(s model.State) bool {
	return s == model.Completed || s == model.Canceled || s == model.Failed || s == model.Escalated || s == model.Blocked || s == model.Ready
}
func needsDecision(s model.State) bool {
	return s == model.AwaitingScope || s == model.AwaitingPlan || s == model.Clarification || s == model.Blocked || s == model.Failed || s == model.Escalated || s == model.Ready || s == model.NativeControl
}
func active(s model.State) bool {
	switch s {
	case model.Intake, model.RequirementsReview, model.Planning, model.Queued, model.Implementing, model.Testing, model.PeerReview, model.Rework, model.Verifying:
		return true
	}
	return false
}
func tone(v any) string {
	s := strings.ToLower(fmt.Sprint(v))
	switch s {
	case "completed", "ready", "verified", "fixed", "ready_for_human_review", "ready to plan":
		return "success"
	case "failed", "blocked", "critical", "high", "hold", "disputed", "escalated":
		return "danger"
	case "awaiting_scope_approval", "awaiting_plan_approval", "awaiting_clarification", "clarify", "challenge", "partially ready", "medium", "open":
		return "warning"
	case "canceled", "deferred", "suggestion", "low":
		return "muted"
	default:
		return "info"
	}
}
