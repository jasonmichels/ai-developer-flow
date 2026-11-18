package web

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"html/template"
	"io"
	"net/http"
	"regexp"
	"strings"

	"developeragent/internal/model"
)

// This interface intentionally cannot approve scope, plans or final release.
// Native clients coordinate ownership; all transitions are revalidated by Act.
func (s *Server) nativeAPI(w http.ResponseWriter, r *http.Request) {
	if r.Header.Get("Origin") != "" || r.Header.Get("Sec-Fetch-Site") != "" {
		http.Error(w, "Native API requires a local command-line client", http.StatusForbidden)
		return
	}
	auth := r.Header.Get("Authorization")
	if !strings.HasPrefix(auth, "Bearer ") {
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}
	candidate := sha256.Sum256([]byte(strings.TrimPrefix(auth, "Bearer ")))
	if subtle.ConstantTimeCompare(candidate[:], s.token[:]) != 1 {
		http.Error(w, "Authentication required", http.StatusUnauthorized)
		return
	}
	parts := strings.Split(strings.TrimPrefix(r.URL.Path, "/api/native/"), "/")
	if len(parts) < 2 || parts[0] != "tasks" || parts[1] == "" {
		http.NotFound(w, r)
		return
	}
	if r.Method == http.MethodGet && len(parts) == 2 {
		detail, err := s.service.GetTask(parts[1])
		if err != nil {
			http.Error(w, err.Error(), http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(model.TaskDetail{Task: nativeStatusTask(detail.Task)})
		return
	}
	if r.Method != http.MethodPost || len(parts) != 3 || parts[2] != "actions" {
		http.NotFound(w, r)
		return
	}
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		http.Error(w, "Send an application/json action", http.StatusUnsupportedMediaType)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 32<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var a model.Action
	if err := decoder.Decode(&a); err != nil {
		http.Error(w, "Invalid native action", http.StatusBadRequest)
		return
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		http.Error(w, "Expected one native action", http.StatusBadRequest)
		return
	}
	switch a.Kind {
	case "native_takeover", "native_prepare", "native_return", "native_finish":
	default:
		http.Error(w, "This API only supports native handoff actions; approvals belong in the dashboard", http.StatusForbidden)
		return
	}
	if a.Text != "" || len(a.Decisions) != 0 {
		http.Error(w, "Native actions cannot revise or approve scope", http.StatusBadRequest)
		return
	}
	task, err := s.service.Act(parts[1], a)
	if err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(nativeStatusTask(task))
}

// Status remains small even after many large run/check artifacts accumulate.
// Detailed evidence stays in the dashboard and the bounded context handoff.
func nativeStatusTask(t model.Task) model.Task {
	return model.Task{ID: t.ID, Title: t.Title, Revision: t.Revision, State: t.State,
		Reason: t.Reason, Native: t.Native, NativeFirst: t.NativeFirst, Simulated: t.Simulated,
		Worktree: t.Worktree, Branch: t.Branch, Implementer: t.Implementer, Reviewer: t.Reviewer,
		ScopeHash: t.ScopeHash, PlanHash: t.PlanHash, ApprovedPlanHash: t.ApprovedPlanHash,
		SnapshotHash: t.SnapshotHash, CreatedAt: t.CreatedAt, UpdatedAt: t.UpdatedAt}
}

func nativeHeld(t model.Task) bool {
	return t.State == model.NativeControl || t.State == model.Pausing
}

func canTakeControl(t model.Task) bool {
	return !t.Simulated && !nativeHeld(t) && t.State != model.Completed &&
		t.Worktree != "" && t.Scope != nil && t.Plan != nil && t.PlanHash != "" && t.ApprovedPlanHash == t.PlanHash
}

var nativeThreadURL = regexp.MustCompile(`^codex://threads/[a-zA-Z0-9-]{1,100}$`)

func nativeURL(raw string) template.URL {
	if !nativeThreadURL.MatchString(raw) {
		return ""
	}
	return template.URL(raw)
}

func nativePhase(t model.Task) string {
	if t.State == model.Ready || t.State == model.Completed {
		return "finish"
	}
	if nativeHeld(t) || t.State == model.Queued || t.State == model.Implementing {
		return "build"
	}
	if t.Worktree != "" {
		return "review"
	}
	return "plan"
}

func currentFinalEvidence(t model.Task) bool {
	if t.SnapshotHash == "" || t.Verification == nil || t.Verification.SnapshotHash != t.SnapshotHash ||
		t.Verification.Recommendation != string(model.Ready) || len(t.Reviews) == 0 || len(t.Checks) == 0 {
		return false
	}
	last := t.Reviews[len(t.Reviews)-1]
	if last.SnapshotHash != t.SnapshotHash || last.Reviewer != t.Reviewer || last.Reviewer == t.Implementer {
		return false
	}
	for _, check := range t.Checks {
		if check.SnapshotHash != t.SnapshotHash || check.ExitCode != 0 {
			return false
		}
	}
	return true
}
