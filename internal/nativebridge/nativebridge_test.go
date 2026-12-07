package nativebridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const fixtureID = "0194bb6a-7ab0-7443-8c6f-299c25c61d0c"

func TestMain(m *testing.M) {
	if os.Getenv("NATIVEBRIDGE_FIXTURE") == "1" {
		os.Exit(runFixture())
	}
	os.Exit(m.Run())
}

func fixtureSetup(t *testing.T, mode string) (string, string, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.md")
	if err := os.WriteFile(contextPath, []byte("Approved scope: fix the retry count.\nApproval gates remain in the workflow."), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("NATIVEBRIDGE_FIXTURE", "1")
	t.Setenv("NATIVEBRIDGE_FIXTURE_MODE", mode)
	t.Setenv("NATIVEBRIDGE_FIXTURE_LOG", filepath.Join(dir, "requests.jsonl"))
	t.Setenv("NATIVEBRIDGE_FIXTURE_ARGS", filepath.Join(dir, "arguments.json"))
	return exe, dir, contextPath
}

func requests(t *testing.T) []map[string]any {
	t.Helper()
	b, err := os.ReadFile(os.Getenv("NATIVEBRIDGE_FIXTURE_LOG"))
	if err != nil {
		t.Fatal(err)
	}
	var values []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var v map[string]any
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatal(err)
		}
		values = append(values, v)
	}
	return values
}

func TestPrepareCodexSeedsPersistentNativeChatWithoutGeneration(t *testing.T) {
	exe, dir, contextPath := fixtureSetup(t, "")
	r, err := Prepare(context.Background(), "codex", dir, contextPath, "Please help steer the approved task.", "Task ABC", exe, "")
	if err != nil {
		t.Fatal(err)
	}
	if r.SessionID != fixtureID || r.OpenURL != "codex://threads/"+fixtureID || r.StartCommand != r.ResumeCommand {
		t.Fatalf("unexpected handoff: %+v", r)
	}
	argsJSON, err := os.ReadFile(os.Getenv("NATIVEBRIDGE_FIXTURE_ARGS"))
	if err != nil {
		t.Fatal(err)
	}
	var args []string
	if json.Unmarshal(argsJSON, &args) != nil || !reflect.DeepEqual(args, []string{"--no-daemon", "--disable", "hooks", "app-server", "--listen", "stdio://"}) {
		t.Fatalf("metadata bridge must disable hooks without replacing native settings: %s", argsJSON)
	}
	var methods []string
	for _, request := range requests(t) {
		method := request["method"].(string)
		methods = append(methods, method)
		if method == "thread/start" {
			p := request["params"].(map[string]any)
			canonical, _ := canonicalDirectory(dir)
			if p["ephemeral"] != false || p["cwd"] != canonical || p["approvalPolicy"] != "on-request" || p["sandbox"] != "workspace-write" {
				t.Fatalf("unsafe thread parameters: %#v", p)
			}
			if p["config"] != nil {
				t.Fatal("native configuration must not be overridden")
			}
		}
		if method == "thread/inject_items" {
			p := request["params"].(map[string]any)
			item := p["items"].([]any)[0].(map[string]any)
			text := item["content"].([]any)[0].(map[string]any)["text"].(string)
			if item["role"] != "user" || !strings.Contains(text, "Approved scope: fix the retry count.") || !strings.Contains(text, "not a transcript") {
				t.Fatalf("context/provenance missing: %#v", item)
			}
		}
	}
	want := []string{"initialize", "initialized", "config/read", "thread/start", "thread/name/set", "thread/inject_items"}
	if !reflect.DeepEqual(methods, want) {
		t.Fatalf("unexpected protocol sequence (generation is forbidden): %v", methods)
	}
}

func TestUpdateContextResumesWithoutGeneration(t *testing.T) {
	exe, _, _ := fixtureSetup(t, "")
	if err := UpdateContext(context.Background(), fixtureID, "Review is complete; inspect the evidence before deciding to commit.", exe); err != nil {
		t.Fatal(err)
	}
	var methods []string
	for _, request := range requests(t) {
		methods = append(methods, request["method"].(string))
		if request["method"] == "thread/resume" {
			p := request["params"].(map[string]any)
			if p["threadId"] != fixtureID || p["excludeTurns"] != true {
				t.Fatalf("unexpected resume: %#v", p)
			}
		}
	}
	if !reflect.DeepEqual(methods, []string{"initialize", "initialized", "config/read", "thread/resume", "thread/inject_items"}) {
		t.Fatalf("unexpected update sequence: %v", methods)
	}
}

func TestNativeCodexUsesDashboardExecutableDiscovery(t *testing.T) {
	exe, dir, contextPath := fixtureSetup(t, "")
	t.Setenv("HOME", dir)
	t.Setenv("PATH", t.TempDir())
	bin := filepath.Join(dir, ".local", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(bin, "codex")
	if err := os.Symlink(exe, path); err != nil {
		t.Fatal(err)
	}
	session, err := Prepare(context.Background(), "codex", dir, contextPath, "Read the handoff", "Task", "codex", "")
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := canonicalDirectory(dir)
	if err != nil {
		t.Fatal(err)
	}
	if session.ResumeCommand != shellCommand(canonical, path, "resume", fixtureID) {
		t.Fatalf("terminal fallback uses a different Codex executable or worktree: %s", session.ResumeCommand)
	}
	if err := UpdateContext(context.Background(), fixtureID, "Read the final checks", "codex"); err != nil {
		t.Fatal(err)
	}
}

func TestCodexRejectsProtocolFailures(t *testing.T) {
	for _, mode := range []string{"malformed", "error", "wrong-id", "missing-result", "invalid-thread-id", "ephemeral", "interactive", "turn-started", "oversized", "early-exit", "active", "unsupported", "hooks-enforced"} {
		t.Run(mode, func(t *testing.T) {
			exe, dir, contextPath := fixtureSetup(t, mode)
			if _, err := Prepare(context.Background(), "codex", dir, contextPath, "Steer this task.", "Task", exe, ""); err == nil {
				t.Fatal("expected a protocol failure")
			}
		})
	}
}

func TestCodexTimeoutStopsProcess(t *testing.T) {
	exe, dir, contextPath := fixtureSetup(t, "timeout")
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := Prepare(ctx, "codex", dir, contextPath, "Steer this task.", "Task", exe, "")
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected deadline, got %v", err)
	}
	if time.Since(start) > 3*time.Second {
		t.Fatal("native handoff process did not stop promptly")
	}
}

func TestPrepareClaudeDoesNotSpawnAndQuotesArguments(t *testing.T) {
	_, dir, contextPath := fixtureSetup(t, "")
	prompt := "A quote ' plus $(touch should-not-exist), `echo no`, and a newline\nremain literal."
	path := filepath.Join(dir, "missing claude ' executable")
	r, err := Prepare(context.Background(), "claude", dir, contextPath, prompt, "Task 'one'", "", path)
	if err != nil {
		t.Fatal(err)
	}
	if !sessionIDPattern.MatchString(r.SessionID) || r.OpenURL != "" {
		t.Fatalf("unexpected Claude handoff: %+v", r)
	}
	if _, err := os.Stat(os.Getenv("NATIVEBRIDGE_FIXTURE_LOG")); !os.IsNotExist(err) {
		t.Fatal("Claude preparation must not launch an agent")
	}
	if !strings.Contains(r.StartCommand, shellQuote(path)) || !strings.Contains(r.StartCommand, "'--session-id' '"+r.SessionID+"'") || !strings.Contains(r.ResumeCommand, "'--resume' '"+r.SessionID+"'") {
		t.Fatalf("missing native commands: %+v", r)
	}
	// Exercise the quote function through a real shell without executing any
	// prompt text; printf receives it as one literal positional argument.
	got, err := exec.Command("/bin/sh", "-c", "printf '%s' "+shellQuote(prompt)).Output()
	if err != nil || string(got) != prompt {
		t.Fatalf("shell quoting changed literal text: %q, %v", got, err)
	}
}

func TestCodexRealIsolatedPersistence(t *testing.T) {
	path := os.Getenv("NATIVEBRIDGE_REAL_CODEX")
	if path == "" {
		t.Skip("opt in with NATIVEBRIDGE_REAL_CODEX; uses only temporary native state and never starts a model turn")
	}
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	t.Setenv("CODEX_SQLITE_HOME", home)
	t.Setenv("OPENAI_API_KEY", "")
	t.Setenv("CODEX_API_KEY", "")
	t.Setenv("CODEX_ACCESS_TOKEN", "")
	configPath := filepath.Join(home, "config.toml")
	config := "[features]\nhooks = true\n"
	if err := os.WriteFile(configPath, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	contextPath := filepath.Join(dir, "context.md")
	if err := os.WriteFile(contextPath, []byte("Native bridge isolated persistence fixture."), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := Prepare(context.Background(), "codex", dir, contextPath, "Read the recorded context when the human continues.", "Isolated persistence fixture", path, "")
	if err != nil {
		t.Fatal(err)
	}
	const refreshed = "Review the final handoff checks in this fixture."
	if err := UpdateContext(context.Background(), r.SessionID, refreshed, path); err != nil {
		t.Fatalf("refresh the saved chat at final handoff: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	c, err := startClient(ctx, path, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer c.close()
	if err := c.initialize(); err != nil {
		t.Fatal(err)
	}
	configResult, err := c.call("config/read", map[string]any{"includeLayers": false})
	if err != nil {
		t.Fatal(err)
	}
	var loaded struct {
		Config struct {
			Features struct {
				Hooks *bool `json:"hooks"`
			} `json:"features"`
		} `json:"config"`
	}
	if json.Unmarshal(configResult, &loaded) != nil || loaded.Config.Features.Hooks == nil || *loaded.Config.Features.Hooks {
		t.Fatalf("metadata-only process did not disable native hooks: %s", configResult)
	}
	unchanged, err := os.ReadFile(configPath)
	if err != nil || string(unchanged) != config {
		t.Fatal("metadata-only hook override modified the native config file")
	}
	raw, err := c.call("thread/read", map[string]any{"threadId": r.SessionID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := threadResponse(raw, r.SessionID); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), "Isolated persistence fixture") {
		t.Fatal("native thread name was not persisted across app-server processes")
	}
	// Read the published history API as well as the metadata. Persisted raw
	// context may precede turn-grouped history, so report its observed shape.
	items, err := c.call("thread/items/list", map[string]any{"threadId": r.SessionID, "limit": 10})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(items), "Native bridge isolated persistence fixture.") || !strings.Contains(string(items), refreshed) {
		t.Log("Raw injected context precedes turn-grouped history; the history API currently returns no visible turn items.")
		var thread struct {
			Thread struct {
				Path string `json:"path"`
			} `json:"thread"`
		}
		if err := json.Unmarshal(raw, &thread); err != nil || thread.Thread.Path == "" {
			t.Fatalf("no persisted rollout path in isolated fixture: %s", raw)
		}
		canonicalHome, _ := filepath.EvalSymlinks(home)
		rel, err := filepath.Rel(canonicalHome, thread.Thread.Path)
		if err != nil || strings.HasPrefix(rel, "..") || filepath.IsAbs(rel) {
			t.Fatal("fixture rollout escaped isolated CODEX_HOME")
		}
		rollout, err := os.ReadFile(thread.Thread.Path)
		if err != nil || !strings.Contains(string(rollout), "Native bridge isolated persistence fixture.") || !strings.Contains(string(rollout), refreshed) {
			t.Fatalf("injected context missing from isolated persisted rollout: %v", err)
		}
	}
	t.Log("Persistent native thread and seeded user context survived a fresh app-server connection; no model turn was started.")
}

func runFixture() int {
	mode := os.Getenv("NATIVEBRIDGE_FIXTURE_MODE")
	for i, arg := range os.Args {
		if arg == "--out" && i+1 < len(os.Args) {
			dir := filepath.Join(os.Args[i+1], "v2")
			_ = os.MkdirAll(dir, 0700)
			if mode == "unsupported" {
				return 0
			}
			for name, keys := range map[string][]string{
				"ThreadStartParams":       {"cwd", "ephemeral", "sandbox", "approvalPolicy"},
				"ThreadInjectItemsParams": {"threadId", "items"},
				"ThreadSetNameParams":     {"threadId", "name"},
				"ThreadResumeParams":      {"threadId", "excludeTurns"},
			} {
				props := map[string]any{}
				for _, k := range keys {
					props[k] = map[string]any{"type": "string"}
				}
				b, _ := json.Marshal(map[string]any{"properties": props})
				_ = os.WriteFile(filepath.Join(dir, name+".json"), b, 0600)
			}
			return 0
		}
	}
	args, _ := json.Marshal(os.Args[1:])
	if err := os.WriteFile(os.Getenv("NATIVEBRIDGE_FIXTURE_ARGS"), args, 0600); err != nil {
		return 2
	}
	log, err := os.OpenFile(os.Getenv("NATIVEBRIDGE_FIXTURE_LOG"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return 2
	}
	defer log.Close()
	scan := bufio.NewScanner(os.Stdin)
	scan.Buffer(make([]byte, 4096), 2<<20)
	encode := json.NewEncoder(os.Stdout)
	for scan.Scan() {
		line := append(append([]byte(nil), scan.Bytes()...), '\n')
		_, _ = log.Write(line)
		var req map[string]any
		if json.Unmarshal(line, &req) != nil {
			return 3
		}
		if req["method"] == "initialized" {
			continue
		}
		if req["method"] == "initialize" {
			switch mode {
			case "timeout":
				time.Sleep(time.Minute)
			case "malformed":
				fmt.Println("not JSON")
				continue
			case "early-exit":
				return 0
			case "oversized":
				fmt.Println(strings.Repeat("x", maxProtocolBytes+1))
				continue
			case "error":
				_ = encode.Encode(map[string]any{"id": req["id"], "error": map[string]any{"code": -32602, "message": "fixture rejection"}})
				continue
			case "wrong-id":
				_ = encode.Encode(map[string]any{"id": 50, "result": map[string]any{}})
				continue
			case "missing-result":
				_ = encode.Encode(map[string]any{"id": req["id"]})
				continue
			case "interactive":
				_ = encode.Encode(map[string]any{"id": "server-request", "method": "item/commandExecution/requestApproval"})
				continue
			case "turn-started":
				_ = encode.Encode(map[string]any{"method": "turn/started"})
				continue
			}
		}
		result := map[string]any{}
		if req["method"] == "config/read" {
			result["config"] = map[string]any{"features": map[string]any{"hooks": mode == "hooks-enforced"}}
		}
		if req["method"] == "thread/start" || req["method"] == "thread/resume" {
			id, status := fixtureID, "idle"
			if mode == "invalid-thread-id" {
				id = "bad-id?path=elsewhere"
			}
			if mode == "active" {
				status = "active"
			}
			result["thread"] = map[string]any{"id": id, "ephemeral": mode == "ephemeral", "status": map[string]string{"type": status}}
		}
		_ = encode.Encode(map[string]any{"method": "thread/status/changed", "params": map[string]any{}})
		_ = encode.Encode(map[string]any{"id": req["id"], "result": result})
	}
	return 0
}
