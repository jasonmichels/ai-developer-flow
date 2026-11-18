package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"developeragent/internal/model"
)

func TestNativeStatusAndActionsRemainSmallWithLargeEvidence(t *testing.T) {
	f := fixture()
	largeLog := "RAW-EVIDENCE-MUST-STAY-IN-DASHBOARD\n" + strings.Repeat("x", 3<<20)
	f.detail.Artifacts = []model.Artifact{
		{Kind: "run", Content: largeLog}, {Kind: "run", Content: largeLog}, {Kind: "check", Content: largeLog},
	}
	f.detail.Task.Checks = []model.Check{{Name: "large-check", Stdout: largeLog, Stderr: largeLog}}
	f.detail.Task.Diff = largeLog
	f.detail.Task.Reviews = []model.Review{{Summary: largeLog}}
	f.detail.Task.State = model.NativeControl
	f.detail.Task.Native = &model.NativeHandoff{
		ID: "handoff-bounded", Provider: "codex", SessionID: "native-session",
		CWD: "/task/worktree", ContextPath: "/task/context.md", ResumeCommand: "codex resume native-session",
	}
	h, err := New(f, testToken)
	if err != nil {
		t.Fatal(err)
	}
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		t.Run(method, func(t *testing.T) {
			path, body := "/api/native/tasks/task-1", ""
			if method == http.MethodPost {
				path += "/actions"
				body = `{"kind":"native_prepare","hash":"handoff-bounded"}`
			}
			r := httptest.NewRequest(method, "http://127.0.0.1:8747"+path, strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+testToken)
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != http.StatusOK {
				t.Fatalf("native request failed: %d %s", w.Code, w.Body.String())
			}
			if w.Body.Len() > 64<<10 || strings.Contains(w.Body.String(), "RAW-EVIDENCE-MUST-STAY-IN-DASHBOARD") {
				t.Fatalf("native response included bulky evidence: %d bytes", w.Body.Len())
			}
			var task model.Task
			if method == http.MethodGet {
				var detail model.TaskDetail
				if err := json.Unmarshal(w.Body.Bytes(), &detail); err != nil {
					t.Fatal(err)
				}
				if len(detail.Artifacts) != 0 || len(detail.Events) != 0 || len(detail.Decisions) != 0 {
					t.Fatal("native status included historical records")
				}
				task = detail.Task
			} else if err := json.Unmarshal(w.Body.Bytes(), &task); err != nil {
				t.Fatal(err)
			}
			if task.ID != "task-1" || task.State != model.NativeControl || task.Native == nil || task.Native.ID != "handoff-bounded" || task.Native.SessionID != "native-session" || task.Native.ContextPath != "/task/context.md" || task.Native.ResumeCommand == "" {
				t.Fatalf("compact response lost handoff information: %+v", task)
			}
			if len(task.Checks) != 0 || len(task.Reviews) != 0 || task.Diff != "" {
				t.Fatal("compact task retained raw check or review history")
			}
		})
	}
	if len(f.actions) != 1 || f.actions[0].Kind != "native_prepare" || f.actions[0].Hash != "handoff-bounded" {
		t.Fatalf("native preparation was not dispatched correctly: %+v", f.actions)
	}
	if len(f.detail.Artifacts) != 3 || f.detail.Artifacts[0].Content != largeLog || f.detail.Task.Checks[0].Stdout != largeLog || f.detail.Task.Reviews[0].Summary != largeLog || f.detail.Task.Diff != largeLog {
		t.Fatal("projecting status changed retained evidence")
	}
}
