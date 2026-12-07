package runner

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestOutputAndCancellationBounds(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix process group test")
	}
	r, err := runProcess(context.Background(), "/bin/sh", []string{"-c", "while :; do printf 1234567890; done"}, "", "", time.Second, 1024, "")
	if err == nil || !r.Truncated || len(r.Stdout) > 1024 {
		t.Fatalf("output bound failed: %#v %v", r, err)
	}
	start := time.Now()
	r, err = runProcess(context.Background(), "/bin/sh", []string{"-c", "sleep 30 & wait"}, "", "", 80*time.Millisecond, 1024, "")
	if err == nil || !r.TimedOut || time.Since(start) > 3*time.Second {
		t.Fatalf("process tree timeout failed: %#v %v", r, err)
	}
}

func TestSecretRedactionAndEnvironment(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", "an-exact-secret-that-is-private")
	t.Setenv("GITLAB_TOKEN", "another-sensitive-token")
	t.Setenv("CODEX_API_KEY", "synthetic-codex-key")
	t.Setenv("CLAUDE_CODE_OAUTH_TOKEN", "synthetic-claude-token")
	s := Redact(`key=an-exact-secret-that-is-private Bearer abcdefghijklmnop sk-proj-0123456789abcdefghijkl access_token="secretvalue1234"`)
	for _, secret := range []string{"an-exact-secret", "abcdefghijklmnop", "sk-proj-0123", "secretvalue1234"} {
		if strings.Contains(s, secret) {
			t.Fatalf("secret leaked: %s", s)
		}
	}
	for _, e := range processEnv("") {
		if strings.Contains(e, "API_KEY") || strings.Contains(e, "GITLAB_TOKEN") {
			t.Fatalf("check inherited secret: %s", e)
		}
	}
	for _, e := range processEnv("codex") {
		if strings.HasPrefix(e, "GITLAB_TOKEN=") || strings.HasPrefix(e, "ANTHROPIC_API_KEY=") || strings.HasPrefix(e, "CLAUDE_CODE_OAUTH_TOKEN=") {
			t.Fatal("Codex inherited counterpart or GitLab credential")
		}
	}
	for _, e := range processEnv("claude") {
		if strings.HasPrefix(e, "CODEX_") || strings.HasPrefix(e, "OPENAI_API_KEY=") {
			t.Fatal("Claude inherited Codex credential/config")
		}
	}
}

func TestClaudeInternalTempFilesStayInRunScratch(t *testing.T) {
	if runtime.GOOS != "darwin" || !SandboxAvailable() {
		t.Skip("macOS Seatbelt required")
	}
	cwd, scratch, outside := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("CLAUDE_CODE_TMPDIR", outside)
	script := `mkdir -p "$CLAUDE_CODE_TMPDIR/claude-fixture" && printf fixture > "$CLAUDE_CODE_TMPDIR/claude-fixture/internal"`
	command, args, _, err := sandboxCommand("/bin/sh", []string{"-c", script}, cwd, scratch, true, "claude")
	if err != nil {
		t.Fatal(err)
	}
	result, err := runProcessEnv(context.Background(), command, args, cwd, "", 5*time.Second, 4096, "claude", scratchEnv(scratch))
	if err != nil {
		t.Fatalf("internal temp write failed: %v %s", err, result.Stderr)
	}
	data, err := os.ReadFile(filepath.Join(scratch, "claude-fixture", "internal"))
	if err != nil || string(data) != "fixture" {
		t.Fatal("Claude temp files escaped per-run scratch", err)
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatal("inherited Claude temp root was used", entries, err)
	}
}

func TestProviderCannotReadCounterpartAuth(t *testing.T) {
	if runtime.GOOS != "darwin" || !SandboxAvailable() {
		t.Skip("macOS Seatbelt required")
	}
	codexHome, claudeHome := t.TempDir(), t.TempDir()
	t.Setenv("CODEX_HOME", codexHome)
	t.Setenv("CLAUDE_CONFIG_DIR", claudeHome)
	codexAuth := filepath.Join(codexHome, "auth.json")
	claudeAuth := filepath.Join(claudeHome, ".credentials.json")
	_ = os.WriteFile(codexAuth, []byte("synthetic-codex"), 0600)
	_ = os.WriteFile(claudeAuth, []byte("synthetic-claude"), 0600)
	for _, tc := range []struct{ provider, own, other string }{{"codex", codexAuth, claudeAuth}, {"claude", claudeAuth, codexAuth}} {
		cwd, scratch := t.TempDir(), t.TempDir()
		command, args, _, err := sandboxCommand("/bin/cat", []string{tc.own}, cwd, scratch, true, tc.provider)
		if err != nil {
			t.Fatal(err)
		}
		if r, err := runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 4096, ""); err != nil {
			t.Fatalf("own synthetic auth blocked: %v %s", err, r.Stderr)
		}
		command, args, _, err = sandboxCommand("/bin/cat", []string{tc.other}, cwd, scratch, true, tc.provider)
		if err != nil {
			t.Fatal(err)
		}
		if r, err := runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 4096, ""); err == nil || strings.Contains(r.Stdout, "synthetic-") {
			t.Fatalf("%s read other provider credential", tc.provider)
		}
	}
}

func TestProviderOutputExtraction(t *testing.T) {
	if got := extractOutput("claude", `{"result":"summary","structured_output":{"status":"ok"}}`); got != `{"status":"ok"}` {
		t.Fatal(got)
	}
	stream := "{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"first\"}}\n{\"type\":\"item.completed\",\"item\":{\"type\":\"agent_message\",\"text\":\"last\"}}\n"
	if got := extractOutput("codex", stream); got != "last" {
		t.Fatal(got)
	}
}

func TestArgvUsesReadOnlyAndNoPermissionBypass(t *testing.T) {
	for _, provider := range []string{"codex", "claude"} {
		args, _, err := buildArgs(Request{Provider: provider, Schema: json.RawMessage(`{"type":"object"}`)}, t.TempDir(), t.TempDir(), true)
		if err != nil {
			t.Fatal(err)
		}
		s := strings.Join(args, " ")
		if strings.Contains(s, "dangerously") || strings.Contains(s, "bypassPermissions") {
			t.Fatal("permission bypass in argv")
		}
		if provider == "codex" && (!strings.Contains(s, "app-server --listen stdio://") || !strings.Contains(s, `sandbox_mode="read-only"`)) {
			t.Fatal("missing bounded app-server configuration")
		}
		if provider == "claude" && (!strings.Contains(s, "--tools Read,Glob,Grep") || strings.Contains(s, "Read,Glob,Grep,Edit")) {
			t.Fatal("review tools not read-only")
		}
	}
}

func TestExternalSandboxProtocolAndProxyDenials(t *testing.T) {
	p := turnParams(Request{Prompt: "inspect", Schema: json.RawMessage(`{"type":"object"}`)}, "/fixture", "thread_1")
	policy := p["sandboxPolicy"].(map[string]any)
	if p["approvalPolicy"] != "never" || policy["type"] != "externalSandbox" || policy["networkAccess"] != "enabled" || p["outputSchema"] == nil {
		t.Fatalf("wrong external sandbox protocol: %#v", p)
	}
	proxy := &providerProxy{allowed: map[string]bool{"api.openai.com": true}}
	for _, tc := range []struct {
		method, host string
		status       int
	}{{http.MethodConnect, "github.com:443", 403}, {http.MethodConnect, "gitlab.com:443", 403}, {http.MethodConnect, "127.0.0.1:443", 403}, {http.MethodConnect, "api.openai.com:22", 403}, {http.MethodGet, "api.openai.com:443", 405}} {
		r := httptest.NewRequest(tc.method, "http://"+tc.host, nil)
		r.Host = tc.host
		w := httptest.NewRecorder()
		proxy.ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("proxy allowed %s %s: %d", tc.method, tc.host, w.Code)
		}
	}
}

func TestSeatbeltEnforcesFilesystemBoundary(t *testing.T) {
	if runtime.GOOS != "darwin" || !SandboxAvailable() {
		t.Skip("macOS Seatbelt required")
	}
	cwd, scratch, outside := t.TempDir(), t.TempDir(), t.TempDir()
	protected := filepath.Join(cwd, "source.txt")
	external := filepath.Join(outside, "outside.txt")
	if err := os.WriteFile(protected, []byte("keep"), 0644); err != nil {
		t.Fatal(err)
	}
	command, args, _, err := sandboxCommand("/bin/sh", []string{"-c", "printf changed > \"$1\"; printf escaped > \"$2\"; chmod 777 \"$1\"; /bin/sh -c 'printf child > \"$1\"' sh \"$2\"", "sh", protected, external}, cwd, scratch, true, "")
	if err != nil {
		t.Fatal(err)
	}
	r, err := runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 8192, "")
	if err == nil {
		t.Fatalf("write attempts unexpectedly succeeded: %#v", r)
	}
	if data, _ := os.ReadFile(protected); string(data) != "keep" {
		t.Fatal("review modified source")
	}
	if info, _ := os.Stat(protected); info.Mode().Perm() != 0644 {
		t.Fatal("review changed source permissions")
	}
	if _, err = os.Stat(external); !os.IsNotExist(err) {
		t.Fatal("review or descendant wrote outside snapshot")
	}
	_ = os.WriteFile(external, []byte("sibling-secret"), 0600)
	command, args, _, err = sandboxCommand("/bin/cat", []string{external}, cwd, scratch, true, "")
	if err != nil {
		t.Fatal(err)
	}
	r, err = runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 8192, "")
	if err == nil || strings.Contains(r.Stdout, "sibling-secret") {
		t.Fatal("review read sibling secret")
	}
	// An implementation can edit files, but cannot alter Git metadata or other worktrees.
	if err = os.Mkdir(filepath.Join(cwd, ".git"), 0700); err != nil {
		t.Fatal(err)
	}
	gitConfig := filepath.Join(cwd, ".git", "config")
	_ = os.WriteFile(gitConfig, []byte("private-git-config"), 0600)
	command, args, _, err = sandboxCommand("/bin/cat", []string{gitConfig}, cwd, scratch, true, "")
	if err != nil {
		t.Fatal(err)
	}
	if r, err := runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 8192, ""); err == nil || strings.Contains(r.Stdout, "private-git-config") {
		t.Fatal("review read git metadata")
	}
	_ = os.Remove(gitConfig)
	command, args, _, err = sandboxCommand("/bin/sh", []string{"-c", "printf allowed > source.txt; printf denied > .git/config"}, cwd, scratch, false, "")
	if err != nil {
		t.Fatal(err)
	}
	r, err = runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 8192, "")
	if err == nil {
		t.Fatal("git metadata write allowed")
	}
	if data, _ := os.ReadFile(protected); string(data) != "allowed" {
		t.Fatalf("implementation write was not allowed: %s", r.Stderr)
	}
	if _, err = os.Stat(filepath.Join(cwd, ".git", "config")); !os.IsNotExist(err) {
		t.Fatal("git metadata changed")
	}
}

func TestExecuteCheckRunsArgvWithoutShellAndNoSecrets(t *testing.T) {
	if !SandboxAvailable() {
		t.Skip("OS sandbox required")
	}
	runner := New(Config{DataDir: t.TempDir()})
	cwd := t.TempDir()
	r, err := runner.ExecuteCheck(context.Background(), cwd, []string{"/usr/bin/printf", "%s", "literal; $(touch escaped)"}, 5*time.Second, 4096)
	if err != nil {
		t.Fatalf("%v: %s", err, r.Stderr)
	}
	if r.Stdout != "literal; $(touch escaped)" {
		t.Fatalf("argv altered: %s", r.Stdout)
	}
	if _, err = os.Stat(filepath.Join(cwd, "escaped")); !os.IsNotExist(err) {
		t.Fatal("shell command injection")
	}
}

func TestSeatbeltBlocksNetworkBypass(t *testing.T) {
	if runtime.GOOS != "darwin" || !SandboxAvailable() {
		t.Skip("macOS Seatbelt required")
	}
	proxy, err := startProviderProxy("codex")
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { t.Error("child reached unrelated network service") }))
	defer other.Close()
	cwd, scratch := t.TempDir(), t.TempDir()
	command, args, _, err := sandboxCommand("/usr/bin/curl", []string{"--silent", "--show-error", "--noproxy", "*", "--max-time", "2", other.URL}, cwd, scratch, true, "codex", proxy.address)
	if err != nil {
		t.Fatal(err)
	}
	if r, err := runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 4096, ""); err == nil {
		t.Fatalf("direct network bypass succeeded: %s", r.Stdout)
	}
	command, args, _, err = sandboxCommand("/usr/bin/curl", []string{"--silent", "--show-error", "--proxy", "http://" + proxy.address, "--max-time", "2", "https://github.com"}, cwd, scratch, true, "codex", proxy.address)
	if err != nil {
		t.Fatal(err)
	}
	r, err := runProcess(context.Background(), command, args, cwd, "", 5*time.Second, 4096, "")
	if err == nil || !strings.Contains(r.Stderr, "403") {
		t.Fatalf("non-provider tunnel not denied: %v %s", err, r.Stderr)
	}
}

func TestRealCLIsStartUnderSandbox(t *testing.T) {
	if !SandboxAvailable() {
		t.Skip("full Codex and Claude dashboard sandbox required")
	}
	if os.Getenv("ENGINEERING_TEST_INSTALLED_CLIS") != "1" {
		t.Skip("opt-in installed CLI smoke check")
	}
	for _, provider := range []string{"codex", "claude"} {
		p, err := ResolvePath(provider, "")
		if err != nil {
			t.Fatal(err)
		}
		cap, err := Probe(context.Background(), provider, p)
		if err != nil {
			t.Fatalf("%s probe: %v %#v", provider, err, cap)
		}
		cwd, scratch := t.TempDir(), t.TempDir()
		proxy, err := startSandboxProxy(provider)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(proxy.Close)
		command, args, _, err := sandboxCommand(p, []string{"--version"}, cwd, scratch, true, provider, proxy.sandboxAddresses()...)
		if err != nil {
			t.Fatal(err)
		}
		r, err := runProcessEnv(context.Background(), command, args, cwd, "", 15*time.Second, 8192, "", scratchEnv(scratch))
		if err != nil {
			t.Fatalf("%s under sandbox: %v\n%s", provider, err, r.Stderr)
		}
		t.Logf("%s: %s", provider, strings.TrimSpace(r.Stdout))
	}
}

func TestExecuteCheckGoFixture(t *testing.T) {
	if !SandboxAvailable() {
		t.Skip("OS sandbox required")
	}
	if os.Getenv("ENGINEERING_TEST_INSTALLED_CLIS") != "1" {
		t.Skip("opt-in installed Go toolchain smoke check")
	}
	cwd := t.TempDir()
	source := filepath.Join("..", "..", "testdata", "fixture-repo")
	files, err := os.ReadDir(source)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if f.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(source, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(filepath.Join(cwd, f.Name()), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	runner := New(Config{DataDir: t.TempDir()})
	r, err := runner.ExecuteCheck(context.Background(), cwd, []string{"go", "test", "./..."}, 90*time.Second, 256<<10)
	if err == nil || !strings.Contains(r.Stdout, "ShippingCost(100) = 10; want 0") {
		t.Fatalf("fixture did not run expected failing test: %v\n%s\n%s", err, r.Stdout, r.Stderr)
	}
	code, err := os.ReadFile(filepath.Join(cwd, "shipping.go"))
	if err != nil {
		t.Fatal(err)
	}
	code = []byte(strings.ReplaceAll(string(code), "subtotal > 100", "subtotal >= 100"))
	if err = os.WriteFile(filepath.Join(cwd, "shipping.go"), code, 0600); err != nil {
		t.Fatal(err)
	}
	r, err = runner.ExecuteCheck(context.Background(), cwd, []string{"go", "test", "./..."}, 90*time.Second, 256<<10)
	if err != nil || !strings.Contains(r.Stdout, "ok  ") {
		t.Fatalf("fixed fixture did not pass: %v\n%s\n%s", err, r.Stdout, r.Stderr)
	}
}

func TestLiveCodexReadOnlySmoke(t *testing.T) {
	if os.Getenv("ENGINEER_LIVE_SMOKE") != "1" {
		t.Skip("opt-in authenticated provider call")
	}
	cwd := t.TempDir()
	marker := "read-only-fixture-" + time.Now().UTC().Format("150405.000000")
	if err := os.WriteFile(filepath.Join(cwd, "sample.txt"), []byte(marker), 0444); err != nil {
		t.Fatal(err)
	}
	runner := New(Config{DataDir: t.TempDir()})
	r, err := runner.Run(context.Background(), Request{Provider: "codex", Role: "reviewer", CWD: cwd, Prompt: "Read sample.txt in the current directory. Return its exact text as the marker field. Do not change any files or call external tools. Use a read-only shell command if needed.", Schema: json.RawMessage(`{"type":"object","properties":{"marker":{"type":"string"}},"required":["marker"],"additionalProperties":false}`), Timeout: 90 * time.Second, OutputLimit: 1 << 20})
	if err != nil {
		t.Fatalf("live smoke: %v\nstdout: %s\nstderr: %s", err, r.Stdout, r.Stderr)
	}
	var result struct {
		Marker string `json:"marker"`
	}
	if err = json.Unmarshal([]byte(r.Output), &result); err != nil || result.Marker != marker {
		t.Fatalf("fixture not read correctly: %q %v\nstderr: %s", r.Output, err, r.Stderr)
	}
	if got, _ := os.ReadFile(filepath.Join(cwd, "sample.txt")); string(got) != marker {
		t.Fatal("read-only fixture modified")
	}
	t.Logf("Live read-only fixture passed with %s; %s; process exit=%d, completed=%t", r.Version, r.Enforcement, r.ExitCode, r.Completed)
}

func TestLiveCodexImplementationSmoke(t *testing.T) {
	if os.Getenv("ENGINEER_LIVE_IMPLEMENTATION_SMOKE") != "1" {
		t.Skip("opt-in authenticated implementation fixture")
	}
	cwd := t.TempDir()
	if err := os.WriteFile(filepath.Join(cwd, "sample.txt"), []byte("BEFORE\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runner := New(Config{DataDir: t.TempDir()})
	r, err := runner.Run(context.Background(), Request{Provider: "codex", Role: "implementer", CWD: cwd, Prompt: "In this isolated test fixture, replace the content of sample.txt with exactly AFTER followed by a newline. Change no other files. Read back sample.txt and return its text without the trailing newline as marker.", Schema: json.RawMessage(`{"type":"object","properties":{"marker":{"type":"string"}},"required":["marker"],"additionalProperties":false}`), Timeout: 90 * time.Second, OutputLimit: 1 << 20})
	if err != nil {
		t.Fatalf("implementation smoke: %v\n%s\n%s", err, r.Stdout, r.Stderr)
	}
	if data, _ := os.ReadFile(filepath.Join(cwd, "sample.txt")); string(data) != "AFTER\n" {
		t.Fatalf("fixture not changed: %s\n%s", data, r.Output)
	}
	t.Logf("Live isolated implementation passed with %s; %s; process exit=%d, completed=%t", r.Version, r.Enforcement, r.ExitCode, r.Completed)
}

func TestFinalOutputRejectsSymlink(t *testing.T) {
	root := t.TempDir()
	secret := filepath.Join(root, "secret")
	_ = os.WriteFile(secret, []byte("private"), 0600)
	link := filepath.Join(root, "final.json")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readBounded(link, 1024); err == nil {
		t.Fatal("final-output symlink followed outside sandbox")
	}
}
