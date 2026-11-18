package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"developeragent/internal/model"
)

const fixtureNativeToken = "fixture-native-token-long-enough-for-authentication"

func nativeFixture(t *testing.T, handler http.HandlerFunc) (string, *httptest.Server) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "auth-token"), []byte(fixtureNativeToken+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	return dir, server
}

func nativeArgs(dir string, server *httptest.Server, extra ...string) []string {
	return append([]string{"-data", dir, "-addr", strings.TrimPrefix(server.URL, "http://"), "-task", "task-test"}, extra...)
}

func TestNativeStatusUsesAuthenticatedAPIWithoutOpeningStore(t *testing.T) {
	dir, server := nativeFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/native/tasks/task-test" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("Authorization") != "Bearer "+fixtureNativeToken || r.Header.Get("Origin") != "" || r.Header.Get("Cookie") != "" {
			t.Error("native authentication headers are incorrect")
		}
		_ = json.NewEncoder(w).Encode(model.TaskDetail{Task: model.Task{ID: "task-test", Title: "Native fixture", State: model.NativeControl, Native: &model.NativeHandoff{
			Provider: "claude", SessionID: "session-fixture", CWD: "/safe/worktree", ContextPath: "/safe/context.md", StartCommand: "claude --session-id session-fixture", ResumeCommand: "claude --resume session-fixture",
		}}})
	})
	var out, diagnostics bytes.Buffer
	if err := runNative(context.Background(), nativeArgs(dir, server), &out, &diagnostics); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Native fixture", "app automation is paused", "/safe/worktree", "/safe/context.md", "session-fixture", "claude --resume"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status missing %q: %s", want, out.String())
		}
	}
	if strings.Contains(out.String()+diagnostics.String(), fixtureNativeToken) {
		t.Fatal("token printed")
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 1 || files[0].Name() != "auth-token" {
		t.Fatalf("native command created data/store files: %v, %v", files, err)
	}
}

func TestNativeTakeoverWaitsBeforePreparation(t *testing.T) {
	var sequence []string
	dir, server := nativeFixture(t, func(w http.ResponseWriter, r *http.Request) {
		task := model.Task{ID: "task-test", State: model.NativeControl, Native: &model.NativeHandoff{ID: "handoff-1"}}
		if r.Method == http.MethodPost {
			var action model.Action
			if err := json.NewDecoder(r.Body).Decode(&action); err != nil {
				t.Error(err)
			}
			sequence = append(sequence, action.Kind)
			if action.Kind == "native_takeover" {
				if action.Provider != "claude" {
					t.Error("provider not forwarded")
				}
				task.State = model.Pausing
			} else if action.Kind == "native_prepare" && action.Hash != "handoff-1" {
				t.Error("prepare omitted current handoff ID")
			}
			_ = json.NewEncoder(w).Encode(task)
			return
		}
		sequence = append(sequence, "status")
		_ = json.NewEncoder(w).Encode(model.TaskDetail{Task: task})
	})
	var out bytes.Buffer
	if err := runNative(context.Background(), nativeArgs(dir, server, "-action", "takeover", "-provider", "claude"), &out, &out); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(sequence, ","); got != "native_takeover,status,native_prepare" {
		t.Fatalf("unsafe takeover sequence: %s", got)
	}
}

func TestNativeActionsKeepApprovalsOutOfCLI(t *testing.T) {
	for _, action := range []string{"approve_scope", "approve_plan", "complete", "post_gitlab", "native_takeover", "../approve_scope"} {
		t.Run(action, func(t *testing.T) {
			var out bytes.Buffer
			if err := runNative(context.Background(), []string{"-task", "task-test", "-action", action}, &out, &out); err == nil || !strings.Contains(err.Error(), "approvals") {
				t.Fatalf("unexpected approval action result: %v", err)
			}
		})
	}
	for _, action := range []string{"prepare", "return", "finish"} {
		t.Run(action, func(t *testing.T) {
			dir, server := nativeFixture(t, func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodGet {
					_ = json.NewEncoder(w).Encode(model.TaskDetail{Task: model.Task{ID: "task-test", Native: &model.NativeHandoff{ID: "handoff-1"}}})
					return
				}
				var got model.Action
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || got.Kind != "native_"+action {
					t.Errorf("wrong action: %+v %v", got, err)
				}
				if got.Hash != "handoff-1" {
					t.Error("action omitted current handoff ID")
				}
				if (action == "return" || action == "finish") && got.Rationale != "All sessions closed; changed the login flow" {
					t.Error("return attestation missing")
				}
				_ = json.NewEncoder(w).Encode(model.Task{ID: "task-test", State: model.Ready})
			})
			args := nativeArgs(dir, server, "-action", action)
			if action == "return" || action == "finish" {
				args = append(args, "-note", "All sessions closed; changed the login flow")
			}
			var out bytes.Buffer
			if err := runNative(context.Background(), args, &out, &out); err != nil {
				t.Fatal(err)
			}
		})
	}
	var out bytes.Buffer
	for _, action := range []string{"return", "finish"} {
		if err := runNative(context.Background(), []string{"-task", "task-test", "-action", action}, &out, &out); err == nil || !strings.Contains(err.Error(), "close all native sessions") {
			t.Fatalf("%s without attestation accepted: %v", action, err)
		}
	}
}

func TestNativeClientRejectsUnsafeDestinationsAndTokenFiles(t *testing.T) {
	validDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(validDir, "auth-token"), []byte(fixtureNativeToken), 0600); err != nil {
		t.Fatal(err)
	}
	for _, addr := range []string{"example.com:8747", "localhost:8747", "0.0.0.0:8747", "192.168.1.1:8747", "127.0.0.1:8747/path", "127.0.0.1:8747@evil.example:80"} {
		if _, err := newNativeClient(validDir, addr); err == nil {
			t.Errorf("unsafe address accepted: %s", addr)
		}
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "auth-token")
	if _, err := newNativeClient(dir, "127.0.0.1:8747"); err == nil {
		t.Fatal("missing token accepted")
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatal("native command created a token")
	}
	if err := os.WriteFile(path, []byte(fixtureNativeToken), 0644); err != nil {
		t.Fatal(err)
	}
	if _, err := readNativeToken(path); err == nil {
		t.Fatal("public token accepted")
	}
	private := filepath.Join(dir, "private-token")
	if err := os.WriteFile(private, []byte(fixtureNativeToken), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(private, path); err != nil {
		t.Fatal(err)
	}
	if _, err := readNativeToken(path); err == nil {
		t.Fatal("symlink token accepted")
	}
}

func TestNativeClientDoesNotFollowRedirectsOrLeakToken(t *testing.T) {
	var redirected atomic.Int64
	var echo atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1) }))
	defer target.Close()
	dir, server := nativeFixture(t, func(w http.ResponseWriter, r *http.Request) {
		if echo.Load() {
			http.Error(w, "unsafe echoed header: "+r.Header.Get("Authorization"), http.StatusForbidden)
			return
		}
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	})
	client, err := newNativeClient(dir, strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	if client.http.Transport.(*http.Transport).Proxy != nil {
		t.Fatal("proxy could receive local bearer token")
	}
	if _, err = client.task(context.Background(), "task-test"); err == nil || !strings.Contains(err.Error(), "redirect") {
		t.Fatalf("redirect not rejected: %v", err)
	}
	if redirected.Load() != 0 {
		t.Fatal("redirect target received a request")
	}
	echo.Store(true)
	if _, err = client.task(context.Background(), "task-test"); err == nil || strings.Contains(err.Error(), fixtureNativeToken) || !strings.Contains(err.Error(), "403") {
		t.Fatalf("unsafe HTTP error: %v", err)
	}
}

func TestNativeClientRejectsBadResponses(t *testing.T) {
	for _, tc := range []struct{ name, body, want string }{
		{"invalid JSON", "not json", "invalid native JSON"},
		{"wrong task", `{"task":{"id":"task-other"}}`, "different task"},
		{"oversized", strings.Repeat("x", nativeResponseLimit+1), "exceeds 8 MiB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, server := nativeFixture(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, tc.body) })
			client, err := newNativeClient(dir, strings.TrimPrefix(server.URL, "http://"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err = client.task(context.Background(), "task-test"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("unexpected response handling: %v", err)
			}
		})
	}
}

func TestNativeWaitHonorsCancellationAndDoesNotPrepare(t *testing.T) {
	var calls atomic.Int64
	dir, server := nativeFixture(t, func(w http.ResponseWriter, r *http.Request) { calls.Add(1) })
	client, err := newNativeClient(dir, strings.TrimPrefix(server.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	started := time.Now()
	_, err = client.waitForControl(ctx, "task-test", model.Task{ID: "task-test", State: model.Pausing})
	if err == nil || time.Since(started) > time.Second || calls.Load() != 0 {
		t.Fatalf("canceled handoff continued: %v, calls %d", err, calls.Load())
	}
}

func TestNativeStatusKeepsSessionsParkedUntilSafeToOpen(t *testing.T) {
	for _, state := range []model.State{model.Pausing, model.PeerReview, model.Ready, model.Completed} {
		var out bytes.Buffer
		printNativeStatus(&out, model.Task{ID: "task-test", State: state, Native: &model.NativeHandoff{StartCommand: "native-launch-sentinel"}})
		if strings.Contains(out.String(), "native-launch-sentinel") {
			t.Errorf("launch command shown before native/final handoff is ready in %s", state)
		}
	}
	var out bytes.Buffer
	printNativeStatus(&out, model.Task{ID: "task-test", State: model.Ready, Native: &model.NativeHandoff{StartCommand: "native-launch-sentinel", FinalPreparedAt: time.Now()}})
	if !strings.Contains(out.String(), "native-launch-sentinel") || !strings.Contains(out.String(), "decide whether to commit") {
		t.Fatal("prepared final handoff was not shown")
	}
}
