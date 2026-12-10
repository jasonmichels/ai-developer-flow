// Package runner executes local agent CLIs as bounded, cancellable subprocesses.
// It never evaluates a command string through a shell.
package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"developeragent/internal/processcontrol"
)

const DefaultOutputLimit = 2 << 20

// Launch state describes the main requested process, not capability or login
// probes. An empty value in older records is unknown, not proof of no launch.
const (
	LaunchNotStarted = "not_started"
	LaunchStarted    = "started"
)

type Config struct {
	CodexPath  string
	ClaudePath string
	DataDir    string
}
type Runner struct{ config Config }

type Request struct {
	// NormalProject is set only by the enabled native paired-review workflow.
	NormalProject string          `json:"-"`
	Provider      string          `json:"provider"`
	Role          string          `json:"role"`
	ReadOnly      bool            `json:"read_only"`
	CWD           string          `json:"cwd"`
	Prompt        string          `json:"-"`
	Schema        json.RawMessage `json:"-"`
	Timeout       time.Duration   `json:"timeout"`
	OutputLimit   int             `json:"output_limit"`
	Model         string          `json:"model,omitempty"`
	// BeforeStart may hold an authorization lock across the actual process
	// start. The returned release function runs after Start returns, including
	// errors, and before OnStarted. A callback error prevents any launch.
	BeforeStart func() (release func(), err error) `json:"-"`
	// OnStarted must return promptly. It records a confirmed main-process
	// launch; failure stops and reaps that process rather than continuing.
	OnStarted func() error `json:"-"`
}

type Result struct {
	Provider    string        `json:"provider,omitempty"`
	Role        string        `json:"role,omitempty"`
	CLIPath     string        `json:"cli_path,omitempty"`
	Version     string        `json:"version,omitempty"`
	Stdout      string        `json:"stdout"`
	Stderr      string        `json:"stderr"`
	Output      string        `json:"output"`
	ExitCode    int           `json:"exit_code"`
	Completed   bool          `json:"completed"`
	StartedAt   time.Time     `json:"started_at"`
	Duration    time.Duration `json:"duration"`
	TimedOut    bool          `json:"timed_out"`
	Canceled    bool          `json:"canceled"`
	Truncated   bool          `json:"truncated"`
	Enforcement string        `json:"enforcement"`
	LaunchState string        `json:"launch_state,omitempty"`
}

type Capability struct {
	Provider         string   `json:"provider"`
	Path             string   `json:"path"`
	Version          string   `json:"version"`
	Available        bool     `json:"available"`
	StructuredOutput bool     `json:"structured_output"`
	ReadOnly         bool     `json:"read_only"`
	Supported        bool     `json:"supported"`
	ExternalSandbox  bool     `json:"external_sandbox"`
	Authenticated    bool     `json:"authenticated"`
	AuthDetail       string   `json:"auth_detail"`
	MissingFlags     []string `json:"missing_flags,omitempty"`
	Error            string   `json:"error,omitempty"`
}

func New(config Config) *Runner { return &Runner{config: config} }

// ResolvePath consults PATH and established application/native-install paths.
func ResolvePath(provider, configured string) (string, error) {
	if provider != "codex" && provider != "claude" {
		return "", errors.New("provider must be codex or claude")
	}
	if configured != "" && configured != provider {
		path, err := exec.LookPath(configured)
		if err != nil {
			return "", err
		}
		return providerExecutable(provider, path)
	}
	home, _ := os.UserHomeDir()
	var candidates []string
	if path, err := exec.LookPath(provider); err == nil {
		candidates = append(candidates, path)
	}
	candidates = append(candidates, installedExecutablePaths(provider, home)...)
	var invalid error
	for _, path := range candidates {
		if st, err := os.Stat(path); err == nil && st.Mode().IsRegular() && st.Mode()&0111 != 0 {
			resolved, err := providerExecutable(provider, path)
			if err == nil {
				return resolved, nil
			}
			if invalid == nil {
				invalid = err
			}
		}
	}
	if invalid != nil {
		return "", invalid
	}
	return "", fmt.Errorf("%s executable not found; configure its absolute path", provider)
}

// installedExecutablePaths returns common installation locations outside PATH.
func installedExecutablePaths(provider, home string) []string {
	var candidates []string
	candidates = append(candidates, filepath.Join(home, ".local", "bin", provider))
	if provider == "codex" && runtime.GOOS == "linux" {
		candidates = append(candidates, filepath.Join(home, ".local", "share", "codex", "desktop-cli", "public", "current", "codex"))
	}
	candidates = append(candidates, filepath.Join("/opt/homebrew/bin", provider), filepath.Join("/usr/local/bin", provider))
	if provider == "codex" {
		if runtime.GOOS == "linux" {
			candidates = append(candidates, "/usr/bin/codex")
		} else {
			candidates = append(candidates, "/Applications/ChatGPT.app/Contents/Resources/codex-cli/CodexCLI.app/Contents/MacOS/codex", "/Applications/Codex.app/Contents/Resources/codex")
		}
	}
	more, _ := filepath.Glob(filepath.Join(home, ".nvm", "versions", "node", "*", "bin", provider))
	candidates = append(candidates, more...)
	return candidates
}

// Probe checks this installation's help, not just a documented version number.
func Probe(ctx context.Context, provider, path string) (Capability, error) {
	c := Capability{Provider: provider}
	p, err := ResolvePath(provider, path)
	if err != nil {
		c.Error = err.Error()
		return c, err
	}
	c.Path = p
	version, err := runProcess(ctx, p, []string{"--version"}, "", "", 10*time.Second, 64<<10, "")
	if err != nil {
		c.Error = "version probe failed: " + err.Error()
		return c, errors.New(c.Error)
	}
	c.Version = strings.TrimSpace(version.Stdout)
	c.Available = true
	args := []string{"--help"}
	if provider == "codex" {
		args = []string{"exec", "--help"}
	}
	help, err := runProcess(ctx, p, args, "", "", 10*time.Second, 256<<10, "")
	if err != nil {
		c.Error = "help probe failed: " + err.Error()
		return c, errors.New(c.Error)
	}
	flags := []string{"--print", "--output-format", "--json-schema", "--permission-mode", "--permission-prompts", "--tools", "--restricted", "--safe-mode", "--no-session-persistence", "--strict-mcp-config", "--mcp-config", "--setting-sources", "--settings", "--no-chrome", "--disable-slash-commands", "--allowedTools", "--disallowedTools"}
	if provider == "codex" {
		flags = []string{"--json", "--output-schema", "--output-last-message", "--sandbox", "--ephemeral", "--ignore-user-config", "--ignore-rules", "--skip-git-repo-check", "--cd", "--config", "--color"}
		rootHelp, rootErr := runProcess(ctx, p, []string{"--help"}, "", "", 10*time.Second, 256<<10, "")
		if rootErr != nil || !strings.Contains(rootHelp.Stdout, "--no-daemon") {
			c.MissingFlags = append(c.MissingFlags, "--no-daemon")
		}
		c.ExternalSandbox = probeCodexExternal(ctx, p)
		if !c.ExternalSandbox {
			c.MissingFlags = append(c.MissingFlags, "app-server externalSandbox/outputSchema protocol")
		}
	}
	for _, flag := range flags {
		if !strings.Contains(help.Stdout, flag) {
			c.MissingFlags = append(c.MissingFlags, flag)
		}
	}
	c.StructuredOutput = strings.Contains(help.Stdout, "--output-schema") || strings.Contains(help.Stdout, "--json-schema")
	c.ReadOnly = providerSandboxAvailable(provider, p)
	c.Supported = len(c.MissingFlags) == 0 && c.ReadOnly
	c.Authenticated, c.AuthDetail = probeAuth(ctx, provider, p)
	if !c.Supported {
		c.Error = "required CLI flags or OS sandbox are unavailable"
		return c, errors.New(c.Error)
	}
	return c, nil
}

func probeAuth(ctx context.Context, provider, path string) (bool, string) {
	args := []string{"login", "status"}
	if provider == "claude" {
		args = []string{"auth", "status", "--json"}
	}
	r, err := runProcess(ctx, path, args, "", "", 10*time.Second, 64<<10, provider)
	if provider == "claude" {
		var state struct {
			LoggedIn bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(r.Stdout), &state) == nil && state.LoggedIn {
			return true, "Signed in"
		}
	} else if err == nil && strings.Contains(strings.ToLower(r.Stdout+r.Stderr), "logged in") {
		return true, "Signed in"
	}
	login := provider + " login"
	if provider == "claude" {
		login = "claude auth login"
	}
	return false, "Not authenticated; run " + login + " in your terminal"
}

func (r *Runner) Probe(ctx context.Context, provider string) (Capability, error) {
	p := r.config.CodexPath
	if provider == "claude" {
		p = r.config.ClaudePath
	}
	return Probe(ctx, provider, p)
}

// Run requires a disposable staging CWD for writable roles. The caller must
// publish validated file changes into the task worktree after completion.
// macOS process-group cleanup cannot reap deliberately detached sessions.
func (r *Runner) Run(ctx context.Context, req Request) (result Result, returnedErr error) {
	result = Result{ExitCode: -1, LaunchState: LaunchNotStarted}
	if req.Prompt == "" {
		return result, errors.New("prompt is required")
	}
	if len(req.Prompt) > 4<<20 {
		return result, errors.New("prompt exceeds 4 MiB")
	}
	if len(req.Schema) > 256<<10 || len(req.Schema) > 0 && !json.Valid(req.Schema) {
		return result, errors.New("invalid or oversized JSON schema")
	}
	readOnly := req.ReadOnly || (req.Role != "implementer" && req.Role != "implementation" && req.Role != "rework")
	cwd, err := validatedDir(req.CWD)
	if err != nil {
		return result, err
	}
	if req.NormalProject != "" {
		return r.runNormalClaude(ctx, req, cwd)
	}
	cap, err := r.Probe(ctx, req.Provider)
	if err != nil {
		return result, err
	}
	if !cap.Authenticated {
		return result, errors.New(cap.AuthDetail)
	}
	scratch, err := r.scratch()
	if err != nil {
		return result, err
	}
	defer os.RemoveAll(scratch)
	// The app-server receives paths inside the provider's filesystem. On
	// Linux its working directory and temporary storage have fixed guest paths.
	req.CWD = cwd
	cliScratch := scratch
	if runtime.GOOS == "linux" && req.Provider == "codex" {
		req.CWD, cliScratch = "/evidence", "/tmp"
	}
	args, finalFile, err := buildArgs(req, req.CWD, cliScratch, readOnly)
	if err != nil {
		return result, err
	}
	runEnv := scratchEnv(scratch)
	if req.Provider == "claude" {
		authEnv, err := claudeCredentialEnv(ctx)
		if err != nil {
			return result, err
		}
		runEnv = append(runEnv, authEnv...)
		privateEnv := append(processEnv("claude"), authEnv...)
		defer func() {
			returnedErr = redactPrivateCredential(&result, returnedErr, privateEnv)
		}()
	}
	if req.Provider == "codex" && runtime.GOOS != "linux" {
		// Use CODEX_HOME for its documented purpose: process-local state. Keep
		// the user's settings/history untouched and expose only saved auth.
		home := os.Getenv("CODEX_HOME")
		if home == "" {
			userHome, _ := os.UserHomeDir()
			home = filepath.Join(userHome, ".codex")
		}
		privateHome := filepath.Join(scratch, "codex-home")
		if err = os.Mkdir(privateHome, 0700); err != nil {
			return result, err
		}
		if st, e := os.Stat(filepath.Join(home, "auth.json")); e == nil && st.Mode().IsRegular() {
			if err = os.Symlink(filepath.Join(home, "auth.json"), filepath.Join(privateHome, "auth.json")); err != nil {
				return result, err
			}
		}
		runEnv = append(runEnv, "CODEX_HOME="+privateHome)
	}
	proxy, err := startSandboxProxy(req.Provider)
	if err != nil {
		return result, err
	}
	defer proxy.Close()
	runEnv = append(runEnv, proxy.environment()...)
	command, wrapped, enforcement, err := sandboxCommand(cap.Path, args, cwd, scratch, readOnly, req.Provider, proxy.sandboxAddresses()...)
	if err != nil {
		return result, err
	}
	var runErr error
	if req.Provider == "codex" {
		result, runErr = runCodexAppServer(ctx, command, wrapped, cwd, req, runEnv)
	} else {
		result, runErr = runProcessEnvStarted(ctx, command, wrapped, cwd, req.Prompt, req.Timeout, req.OutputLimit, req.Provider, runEnv, req.BeforeStart, req.OnStarted)
	}
	result.Provider = req.Provider
	result.Role = req.Role
	result.CLIPath = cap.Path
	result.Version = cap.Version
	result.Enforcement = enforcement
	// Only bounded, redacted output leaves this package.
	if finalFile != "" {
		data, readErr := readBounded(finalFile, resultLimit(req.OutputLimit))
		if readErr == nil {
			result.Output = Redact(string(data))
		} else if !os.IsNotExist(readErr) && runErr == nil {
			runErr = readErr
		}
	}
	if result.Output == "" {
		result.Output = extractOutput(req.Provider, result.Stdout)
	}
	if req.Provider == "claude" {
		var envelope struct {
			IsError bool   `json:"is_error"`
			Subtype string `json:"subtype"`
		}
		if json.Unmarshal([]byte(result.Stdout), &envelope) == nil && envelope.IsError && runErr == nil {
			runErr = fmt.Errorf("Claude returned an error result: %s", envelope.Subtype)
			result.ExitCode = 1
		}
	}
	if runErr == nil && len(req.Schema) > 0 && !json.Valid([]byte(result.Output)) {
		runErr = errors.New("agent completed without valid structured JSON; preserve output and escalate")
	}
	if req.Provider == "claude" {
		result.Completed = runErr == nil
	}
	if runErr != nil {
		result.Completed = false
	}
	return result, runErr
}

func buildArgs(req Request, cwd, scratch string, readOnly bool) ([]string, string, error) {
	if req.Provider == "codex" {
		args := []string{"--no-daemon", "app-server", "--listen", "stdio://", "--strict-config", "--config", `approval_policy="never"`, "--config", `sandbox_mode="read-only"`, "--config", `web_search="disabled"`, "--config", `allow_login_shell=false`, "--config", "log_dir=" + strconv.Quote(scratch), "--config", "sqlite_home=" + strconv.Quote(scratch)}
		return args, "", nil
	}
	if req.Provider != "claude" {
		return nil, "", errors.New("unsupported provider")
	}
	tools := "Read,Glob,Grep"
	if !readOnly {
		tools += ",Edit,Write,Bash"
	}
	// The runner's macOS Seatbelt or Linux Bubblewrap policy applies to the
	// whole process. Disable Claude's nested shell sandbox (unsupported under
	// Seatbelt); keep dontAsk and the explicit tool allowlist.
	settings := `{"disableAllHooks":true,"sandbox":{"enabled":false,"allowUnsandboxedCommands":false}}`
	args := []string{"--print", "--output-format", "json", "--restricted", "--safe-mode", "--no-chrome", "--disable-slash-commands", "--no-session-persistence", "--permission-mode", "dontAsk", "--permission-prompts", "none", "--tools", tools, "--allowedTools", tools, "--disallowedTools", "mcp__*", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`, "--setting-sources", "", "--settings", settings}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	if len(req.Schema) > 0 {
		args = append(args, "--json-schema", string(req.Schema))
	}
	return args, "", nil
}

// ExecuteCheck requires a disposable staging CWD and runs an engine-approved
// argv inside the same OS write boundary,
// without provider credentials or network access. The engine owns the command
// allowlist and must approve each configured command before calling this.
func (r *Runner) ExecuteCheck(ctx context.Context, cwd string, argv []string, timeout time.Duration, outputLimit int) (result Result, err error) {
	result = Result{ExitCode: -1, LaunchState: LaunchNotStarted}
	if len(argv) == 0 || argv[0] == "" {
		return result, errors.New("check argv is empty")
	}
	dir, err := validatedDir(cwd)
	if err != nil {
		return result, err
	}
	path, err := exec.LookPath(argv[0])
	if err != nil {
		return result, err
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return result, err
	}
	scratch, err := r.scratch()
	if err != nil {
		return result, err
	}
	defer func() {
		if cleanupErr := removeCheckScratch(scratch); cleanupErr != nil {
			err = errors.Join(err, fmt.Errorf("remove check scratch: %w", cleanupErr))
			result.ExitCode = -1
		}
	}()
	command, args, enforcement, err := sandboxCommand(path, argv[1:], dir, scratch, false, "")
	if err != nil {
		return result, err
	}
	result, err = runProcessEnv(ctx, command, args, dir, "", timeout, outputLimit, "", scratchEnv(scratch))
	result.Enforcement = enforcement
	result.CLIPath = path
	result.Role = "check"
	return result, err
}

// Dependency managers can leave read-only directories behind. Restore only
// directory permissions in this run's scratch before retrying removal, even
// if a check was canceled or failed partway through dependency extraction.
func removeCheckScratch(scratch string) error {
	if err := os.RemoveAll(scratch); err == nil {
		return nil
	}
	parent, err := os.OpenRoot(filepath.Dir(scratch))
	if err != nil {
		return err
	}
	defer parent.Close()
	dir := filepath.Base(scratch)
	if err := parent.Chmod(dir, 0700); err != nil {
		return err
	}
	root, err := parent.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	err = fs.WalkDir(root.FS(), ".", func(name string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.IsDir() {
			return root.Chmod(name, 0700)
		}
		return nil
	})
	return errors.Join(err, parent.RemoveAll(dir))
}

func (r *Runner) scratch() (string, error) {
	root := r.config.DataDir
	if root == "" {
		root = os.TempDir()
	}
	root = filepath.Join(root, "runner")
	if err := os.MkdirAll(root, 0700); err != nil {
		return "", err
	}
	p, err := os.MkdirTemp(root, "run-")
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(p)
}
func validatedDir(path string) (string, error) {
	if path == "" {
		return "", errors.New("explicit working directory is required")
	}
	p, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	p, err = filepath.EvalSymlinks(p)
	if err != nil {
		return "", err
	}
	i, err := os.Stat(p)
	if err != nil {
		return "", err
	}
	if !i.IsDir() {
		return "", errors.New("working directory is not a directory")
	}
	return p, nil
}
func resultLimit(limit int) int {
	if limit <= 0 {
		return DefaultOutputLimit
	}
	if limit > 16<<20 {
		return 16 << 20
	}
	return limit
}
func readBounded(path string, limit int) ([]byte, error) {
	before, e := os.Lstat(path)
	if e != nil {
		return nil, e
	}
	if !before.Mode().IsRegular() {
		return nil, errors.New("final agent output is not a regular file")
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	i, e := f.Stat()
	if e != nil {
		return nil, e
	}
	if !i.Mode().IsRegular() || !os.SameFile(before, i) || i.Size() > int64(limit) {
		return nil, errors.New("final agent output exceeds limit or is not a regular file")
	}
	data, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if e != nil {
		return nil, e
	}
	if len(data) > limit {
		return nil, errors.New("final agent output exceeds limit")
	}
	return data, nil
}

func extractOutput(provider, stdout string) string {
	if provider == "claude" {
		var e struct {
			Result     string          `json:"result"`
			Structured json.RawMessage `json:"structured_output"`
		}
		if json.Unmarshal([]byte(stdout), &e) == nil {
			if len(e.Structured) > 0 && string(e.Structured) != "null" {
				return string(e.Structured)
			}
			return e.Result
		}
		return ""
	}
	var last string
	s := bufio.NewScanner(strings.NewReader(stdout))
	s.Buffer(make([]byte, 4096), 16<<20)
	for s.Scan() {
		var e struct {
			Type string `json:"type"`
			Item struct {
				Type string `json:"type"`
				Text string `json:"text"`
			} `json:"item"`
		}
		if json.Unmarshal(s.Bytes(), &e) == nil && e.Type == "item.completed" && e.Item.Type == "agent_message" {
			last = e.Item.Text
		}
	}
	return last
}

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?i)(bearer[ \t]+)[a-z0-9._~+/=-]{12,}`),
	regexp.MustCompile(`\b(?:sk-(?:ant-|proj-)?|glpat-|gh[pousr]_|github_pat_)[A-Za-z0-9_-]{12,}\b`),
	regexp.MustCompile(`(?i)((?:api[_-]?key|access[_-]?token|refresh[_-]?token|authorization|password)["']?\s*[:=]\s*["']?)[^\s"',}]{8,}`),
}

func Redact(s string) string {
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_ACCESS_TOKEN", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN", "GITLAB_TOKEN", "GITHUB_TOKEN", "GH_TOKEN", "GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		if v := os.Getenv(key); len(v) >= 8 {
			s = strings.ReplaceAll(s, v, "[REDACTED]")
		}
	}
	s = secretPatterns[0].ReplaceAllString(s, "${1}[REDACTED]")
	s = secretPatterns[1].ReplaceAllString(s, "[REDACTED]")
	s = secretPatterns[2].ReplaceAllString(s, "${1}[REDACTED]")
	return s
}

type capture struct {
	mu        sync.Mutex
	buf       []byte
	limit     int
	truncated bool
	cancel    context.CancelFunc
}

func (c *capture) Write(p []byte) (int, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	n := len(p)
	left := c.limit - len(c.buf)
	if len(p) > left {
		p = p[:left]
		c.truncated = true
		c.cancel()
	}
	c.buf = append(c.buf, p...)
	return n, nil
}
func (c *capture) text() (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return Redact(string(c.buf)), c.truncated
}

func processEnv(provider string) []string {
	keys := []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ", "SSL_CERT_FILE", "SSL_CERT_DIR"}
	if provider == "codex" {
		keys = append(keys, "CODEX_HOME", "CODEX_API_KEY", "OPENAI_API_KEY", "CODEX_ACCESS_TOKEN")
	}
	if provider == "claude" {
		keys = append(keys, "CLAUDE_CONFIG_DIR", "ANTHROPIC_API_KEY", "CLAUDE_CODE_OAUTH_TOKEN")
	}
	env := make([]string, 0, len(keys)+8)
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return append(env, "NO_COLOR=1", "TERM=dumb", "CI=1", "GIT_TERMINAL_PROMPT=0", "GIT_CONFIG_NOSYSTEM=1", "DISABLE_AUTOUPDATER=1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1")
}

func runProcess(parent context.Context, path string, args []string, cwd, input string, timeout time.Duration, limit int, provider string) (Result, error) {
	return runProcessEnv(parent, path, args, cwd, input, timeout, limit, provider, nil)
}

func scratchEnv(scratch string) []string {
	// Claude's internal temp root is independent of TMPDIR. Route both into
	// this run's already permitted scratch directory rather than granting
	// writes to the shared /tmp/claude-<uid> directory.
	return []string{"TMPDIR=" + scratch, "CLAUDE_CODE_TMPDIR=" + scratch, "XDG_CACHE_HOME=" + filepath.Join(scratch, "cache"), "GOCACHE=" + filepath.Join(scratch, "go-cache"), "CLAUDE_CODE_DEBUG_LOGS_DIR=" + scratch}
}

func runProcessEnv(parent context.Context, path string, args []string, cwd, input string, timeout time.Duration, limit int, provider string, extraEnv []string) (Result, error) {
	return runProcessEnvStarted(parent, path, args, cwd, input, timeout, limit, provider, extraEnv, nil, nil)
}

// startProcess keeps a caller's optional launch authorization lock across the
// OS start boundary. OnStarted deliberately runs after that lock is released.
func startProcess(cmd *exec.Cmd, beforeStart func() (func(), error)) error {
	if beforeStart != nil {
		release, err := beforeStart()
		if release != nil {
			defer release()
		}
		if err != nil {
			return fmt.Errorf("authorize process start: %w", err)
		}
	}
	return cmd.Start()
}

func runProcessEnvStarted(parent context.Context, path string, args []string, cwd, input string, timeout time.Duration, limit int, provider string, extraEnv []string, beforeStart func() (func(), error), onStarted func() error) (Result, error) {
	return runProcessWithEnv(parent, path, args, cwd, input, timeout, limit, append(processEnv(provider), extraEnv...), beforeStart, onStarted)
}

// A nil environment inherits the ordinary installed CLI environment.
func runProcessWithEnv(parent context.Context, path string, args []string, cwd, input string, timeout time.Duration, limit int, environment []string, beforeStart func() (func(), error), onStarted func() error) (Result, error) {
	r := Result{StartedAt: time.Now().UTC(), ExitCode: -1, LaunchState: LaunchNotStarted}
	if timeout <= 0 {
		timeout = 15 * time.Minute
	}
	limit = resultLimit(limit)
	timed, cancelTime := context.WithTimeout(parent, timeout)
	defer cancelTime()
	ctx, cancel := context.WithCancel(timed)
	defer cancel()
	out, errout := &capture{limit: limit, cancel: cancel}, &capture{limit: limit, cancel: cancel}
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir = cwd
	cmd.Env = environment
	cmd.Stdin = strings.NewReader(input)
	cmd.Stdout = out
	cmd.Stderr = errout
	processcontrol.Configure(cmd)
	cmd.WaitDelay = 2 * time.Second
	err := startProcess(cmd, beforeStart)
	var launchErr error
	if err == nil {
		r.LaunchState = LaunchStarted
		if onStarted != nil {
			if launchErr = onStarted(); launchErr != nil {
				cancel()
				processcontrol.Cleanup(cmd)
			}
		}
		err = cmd.Wait()
	}
	processcontrol.Cleanup(cmd)
	r.Duration = time.Since(r.StartedAt)
	if cmd.ProcessState != nil {
		r.ExitCode = cmd.ProcessState.ExitCode()
	}
	var ot, et bool
	r.Stdout, ot = out.text()
	r.Stderr, et = errout.text()
	r.Truncated = ot || et
	r.TimedOut = errors.Is(timed.Err(), context.DeadlineExceeded)
	r.Canceled = parent.Err() != nil && !r.TimedOut
	if launchErr != nil {
		return r, fmt.Errorf("record process launch: %w", launchErr)
	}
	if r.Truncated {
		return r, errors.New("process output limit exceeded; process group canceled")
	}
	if r.TimedOut {
		return r, fmt.Errorf("process timed out after %s", timeout)
	}
	if r.Canceled {
		return r, parent.Err()
	}
	if err != nil {
		return r, fmt.Errorf("process failed (exit %d): %w", r.ExitCode, err)
	}
	return r, nil
}
