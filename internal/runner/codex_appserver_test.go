package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"
)

// This child process behaves like the documented server protocol, validates the
// host's permissions, and never invokes a model or accesses account state.
func TestRPCFixtureProcess(t *testing.T) {
	if os.Getenv("ENGINEERING_RPC_FIXTURE") != "1" {
		return
	}
	s := bufio.NewScanner(os.Stdin)
	s.Buffer(make([]byte, 4096), 1<<20)
	read := func() map[string]any {
		if !s.Scan() {
			os.Exit(21)
		}
		var m map[string]any
		if json.Unmarshal(s.Bytes(), &m) != nil {
			os.Exit(22)
		}
		return m
	}
	write := func(v any) { _ = json.NewEncoder(os.Stdout).Encode(v) }
	if read()["method"] != "initialize" {
		os.Exit(23)
	}
	write(map[string]any{"id": 0, "result": map[string]any{"userAgent": "fixture"}})
	if read()["method"] != "initialized" {
		os.Exit(24)
	}
	m := read()
	if m["method"] != "thread/start" || m["params"].(map[string]any)["ephemeral"] != true || m["params"].(map[string]any)["cwd"] != "/fixture" {
		os.Exit(25)
	}
	write(map[string]any{"id": 1, "result": map[string]any{"thread": map[string]string{"id": "thread_fixture"}}})
	m = read()
	p := m["params"].(map[string]any)
	policy := p["sandboxPolicy"].(map[string]any)
	if m["method"] != "turn/start" || p["approvalPolicy"] != "never" || policy["type"] != "externalSandbox" || p["cwd"] != "/fixture" {
		os.Exit(26)
	}
	text := p["input"].([]any)[0].(map[string]any)["text"].(string)
	if text == "approval" {
		write(map[string]any{"id": 99, "method": "item/commandExecution/requestApproval", "params": map[string]any{}})
		m = read()
		if m["result"].(map[string]any)["decision"] != "cancel" {
			os.Exit(27)
		}
		os.Exit(0)
	}
	if text == "malformed" {
		fmt.Println("not-json")
		os.Exit(0)
	}
	write(map[string]any{"id": 2, "result": map[string]any{"turn": map[string]string{"id": "turn_fixture", "status": "inProgress"}}})
	write(map[string]any{"method": "item/completed", "params": map[string]any{"threadId": "thread_fixture", "item": map[string]string{"type": "agentMessage", "text": `{"marker":"fixture"}`}}})
	write(map[string]any{"method": "turn/completed", "params": map[string]any{"threadId": "thread_fixture", "turn": map[string]any{"status": "completed", "error": nil}}})
	os.Exit(0)
}

func TestAppServerProtocolLifecycle(t *testing.T) {
	r, err := runCodexAppServer(context.Background(), os.Args[0], []string{"-test.run=TestRPCFixtureProcess"}, t.TempDir(), Request{CWD: "/fixture", Prompt: "inspect", Timeout: 5 * time.Second, Schema: json.RawMessage(`{"type":"object"}`)}, []string{"ENGINEERING_RPC_FIXTURE=1"})
	if err != nil || r.Output != `{"marker":"fixture"}` || r.ExitCode != 0 {
		t.Fatalf("protocol failed: %#v %v", r, err)
	}
}
func TestAppServerRefusesInteractiveExceptions(t *testing.T) {
	r, err := runCodexAppServer(context.Background(), os.Args[0], []string{"-test.run=TestRPCFixtureProcess"}, t.TempDir(), Request{CWD: "/fixture", Prompt: "approval", Timeout: 5 * time.Second}, []string{"ENGINEERING_RPC_FIXTURE=1"})
	if err == nil || !strings.Contains(err.Error(), "interactive action") {
		t.Fatalf("approval was not rejected: %#v %v", r, err)
	}
}
func TestAppServerRejectsMalformedProtocol(t *testing.T) {
	_, err := runCodexAppServer(context.Background(), os.Args[0], []string{"-test.run=TestRPCFixtureProcess"}, t.TempDir(), Request{CWD: "/fixture", Prompt: "malformed", Timeout: 5 * time.Second}, []string{"ENGINEERING_RPC_FIXTURE=1"})
	if err == nil || !strings.Contains(err.Error(), "malformed JSON") {
		t.Fatalf("malformed output accepted: %v", err)
	}
}
