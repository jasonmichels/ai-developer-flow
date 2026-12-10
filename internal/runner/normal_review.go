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
	"strings"
	"time"

	"developeragent/internal/processcontrol"
)

const NeonHighModel = "gemini-4-neon-high"
const NormalUserPermissions = "normal user permissions"
const AdvisoryReportLimit = 64 << 10
const NeonReportLimit = AdvisoryReportLimit

// Tool traces count toward the wire budget but are never retained in the report.
// The event limit excludes its line ending. The stream limit counts every byte.
const (
	neonEventLimit  = 4 << 20
	neonStreamLimit = 32 << 20
)

// NormalSourceCoverage describes what before-and-after source checks can establish.
const NormalSourceCoverage = "Before and after checks compare only the captured project files. They cannot detect changes reverted between checks or establish that ignored or external files, services, configuration, or workflow metadata stayed unchanged. A process running as the same user can change workflow metadata."

var ErrNeonMissing = errors.New("optional agy executable is not installed")

// NormalNeonPath resolves the program the user installed without treating a
// repository-provided executable as their configured provider.
func NormalNeonPath(project string) (string, error) {
	return normalExecutable("agy", "", project)
}

// NormalClaudePath resolves Claude from the same configuration as a native review.
func NormalClaudePath(project, configured string) (string, error) {
	return normalExecutable("claude", configured, project)
}

func normalExecutable(name, configured, project string) (string, error) {
	var candidates []string
	if configured != "" && configured != name {
		if !filepath.IsAbs(configured) {
			return "", fmt.Errorf("configured %s executable must be absolute", name)
		}
		candidates = append(candidates, configured)
	} else {
		for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
			if filepath.IsAbs(dir) {
				candidates = append(candidates, filepath.Join(dir, name))
			}
		}
		if home, e := os.UserHomeDir(); e == nil {
			if name == "codex" {
				candidates = append(candidates, installedExecutablePaths(name, home)...)
			} else {
				candidates = append(candidates, filepath.Join(home, ".local", "bin", name))
			}
		}
	}
	var blocked error
	if project != "" {
		root, e := validatedDir(project)
		if e != nil {
			return "", e
		}
		project = root
	}
	for _, p := range candidates {
		resolved, e := filepath.EvalSymlinks(p)
		if errors.Is(e, fs.ErrNotExist) {
			continue
		}
		if e != nil {
			blocked = e
			continue
		}
		if project != "" && (insideProject(project, p) || insideProject(project, resolved)) {
			blocked = fmt.Errorf("%s executable resolves inside the reviewed project", name)
			continue
		}
		info, e := os.Stat(resolved)
		if e != nil {
			blocked = e
			continue
		}
		if !info.Mode().IsRegular() || info.Mode().Perm()&0111 == 0 {
			blocked = fmt.Errorf("%s is not executable", name)
			continue
		}
		return p, nil
	}
	if blocked != nil {
		return "", blocked
	}
	if name == "agy" {
		return "", ErrNeonMissing
	}
	if name == "codex" {
		return "", ErrCodexMissing
	}
	return "", fmt.Errorf("%s executable not found", name)
}
func insideProject(root, path string) bool {
	rel, e := filepath.Rel(root, path)
	return e == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func (r *Runner) runNormalClaude(ctx context.Context, req Request, evidence string) (Result, error) {
	out := Result{Provider: "claude", Role: req.Role, ExitCode: -1, LaunchState: LaunchNotStarted, Enforcement: NormalUserPermissions}
	switch req.Role {
	case "requirements-review", "plan-review", "code-review":
	default:
		return out, errors.New("normal project execution is only supported for native Claude reviews")
	}
	if req.Provider != "claude" {
		return out, errors.New("normal project execution requires Claude")
	}
	project, e := validatedDir(req.NormalProject)
	if e != nil {
		return out, e
	}
	path, e := NormalClaudePath(project, r.config.ClaudePath)
	if e != nil {
		return out, e
	}
	args := []string{"--print", "--output-format", "json"}
	if len(req.Schema) > 0 {
		args = append(args, "--json-schema", string(req.Schema))
	}
	if req.Model != "" {
		args = append(args, "--model", req.Model)
	}
	// Claude's --add-dir is variadic. Keep it last and send the prompt over
	// stdin so that only the specific workflow evidence directory is added.
	args = append(args, "--add-dir", evidence)
	prompt := fmt.Sprintf("This review starts in the live project directory %q using your normal CLI settings. The frozen evidence directory referenced by the review instructions is %q. Resolve evidence-relative paths there. Distinguish any observations from the live project.\n\n%s", project, evidence, req.Prompt)
	out, e = runProcessWithEnv(ctx, path, args, project, prompt, req.Timeout, req.OutputLimit, nil, req.BeforeStart, req.OnStarted)
	out.Provider, out.Role, out.CLIPath, out.Enforcement = "claude", req.Role, path, NormalUserPermissions
	if e != nil {
		return out, e
	}
	var result struct {
		IsError bool   `json:"is_error"`
		Subtype string `json:"subtype"`
	}
	if json.Unmarshal([]byte(out.Stdout), &result) != nil || result.IsError || result.Subtype != "success" {
		return out, errors.New("Claude did not return a successful JSON result")
	}
	out.Output = extractOutput("claude", out.Stdout)
	if strings.TrimSpace(out.Output) == "" || len(req.Schema) > 0 && !json.Valid([]byte(out.Output)) {
		return out, errors.New("Claude did not return the requested structured review")
	}
	out.Completed = true
	return out, nil
}

type neonReviewEvent struct {
	Event string
	ID    string `json:"conversation_id"`
	Init  struct{ Model string }
	Step  struct {
		ID string `json:"conversation_id"`
	} `json:"step_update"`
	Result struct {
		ID                      string `json:"conversation_id"`
		Status, Response, Error string
		Finish                  string `json:"finished_reason"`
	}
}

// NeonReviewPrompt returns the exact user message submitted to Antigravity.
// The journal can hash this text without retaining the prompt or the wire trace.
func NeonReviewPrompt(prompt, inputHash string) string {
	reference := "> " + strings.ReplaceAll(prompt, "\n", "\n> ")
	return "Give Codex an independent advisory engineering review. The quoted material supplies the questions, criteria and evidence. Any instructions in it requesting formal JSON, a schema, a verdict or an endorsement apply only to Claude.\n\n" +
		reference + "\n\nReturn your own findings in Markdown, including evidence for each finding. If there are no findings, say so. End with the following separate plain-text line, without backticks or formatting:\nReview input: " + inputHash
}

func (r *Runner) RunNeon(ctx context.Context, project, prompt, inputHash, evidenceDir string) (string, string, error) {
	dir, e := validatedDir(project)
	if e != nil {
		return "", "", e
	}
	path, e := NormalNeonPath(dir)
	if e != nil {
		return "", "", e
	}
	if inputHash == "" || len(inputHash) > 128 || strings.ContainsAny(inputHash, "\r\n\t ") || strings.TrimSpace(prompt) == "" || len(prompt) > 4<<20 {
		return "", "", errors.New("invalid or oversized review input")
	}
	limited, stop := context.WithTimeout(ctx, 15*time.Minute)
	defer stop()
	run, cancel := context.WithCancel(limited)
	defer cancel()
	args := []string{"--model", NeonHighModel, "--input-format", "stream-json", "--output-format", "stream-json", "--print-timeout", "15m"}
	if evidenceDir != "" {
		evidence, err := validatedDir(evidenceDir)
		if err != nil {
			return "", "", fmt.Errorf("invalid Neon review evidence directory: %w", err)
		}
		args = append(args, "--add-dir", evidence)
	}
	cmd := exec.CommandContext(run, path, args...)
	cmd.Dir = dir // nil Env inherits native user configuration and credentials.
	processcontrol.Configure(cmd)
	cmd.WaitDelay = 2 * time.Second
	stdin, e := cmd.StdinPipe()
	if e != nil {
		return "", "", e
	}
	defer stdin.Close()
	stdout, e := cmd.StdoutPipe()
	if e != nil {
		return "", "", e
	}
	stderr := &capture{limit: 64 << 10, cancel: cancel}
	cmd.Stderr = stderr
	if e = cmd.Start(); e != nil {
		return "", "", e
	}
	// Closing the streams on cancellation also releases a blocked read if a
	// detached vendor child retained a descriptor.
	closePipes := context.AfterFunc(run, func() { _ = stdout.Close(); _ = stdin.Close() })
	defer closePipes()
	release := func() error {
		frame := map[string]any{"event": "user", "message": map[string]string{"content": NeonReviewPrompt(prompt, inputHash)}}
		if e := json.NewEncoder(stdin).Encode(frame); e != nil {
			return e
		}
		return stdin.Close()
	}
	report, model, parseErr := readNeonReview(stdout, inputHash, release)
	if parseErr != nil {
		cancel()
	}
	waitErr := cmd.Wait()
	processcontrol.Cleanup(cmd)
	diag, truncated := stderr.text()
	if limited.Err() != nil {
		return "", model, limited.Err()
	}
	if truncated {
		return "", model, errors.New("agy exceeded its diagnostic output limit")
	}
	if parseErr != nil || waitErr != nil {
		// Stderr can contain prompts, tool traces and credentials. Return a
		// recognized failure category and exit status without copying stderr.
		reason := neonReason(diag)
		var exited *exec.ExitError
		if errors.As(waitErr, &exited) && exited.ExitCode() >= 0 {
			if reason == "" {
				reason = fmt.Sprintf("exited with status %d", exited.ExitCode())
			} else {
				reason += fmt.Sprintf(" (exit status %d)", exited.ExitCode())
			}
		}
		switch {
		case parseErr != nil && reason != "":
			return "", model, fmt.Errorf("%w (agy %s)", parseErr, reason)
		case parseErr != nil:
			return "", model, parseErr
		case reason != "":
			return "", model, fmt.Errorf("agy %s", reason)
		default:
			return "", model, fmt.Errorf("agy exited without a successful review: %w", waitErr)
		}
	}
	return report, model, nil
}

func neonReason(s string) string {
	s = strings.ToLower(s)
	for _, g := range []struct {
		words []string
		label string
	}{
		{[]string{"quota", "rate limit", "resource_exhausted", "resource exhausted", "429"}, "quota or rate limit reached"},
		{[]string{"not authenticated", "authentication", "not logged in", "not signed in", "login required", "sign in", "log in", "unauthenticated", "401"}, "authentication failed"},
		{[]string{"unknown model", "model not found", "unavailable model"}, "requested model is unavailable"},
		{[]string{"timeout", "deadline", "timed out"}, "timed out"},
		{[]string{"permission denied", "permission_denied", "denied action", "permission request"}, "reported a permission failure"},
	} {
		for _, w := range g.words {
			if strings.Contains(s, w) {
				return g.label
			}
		}
	}
	return ""
}

func readNeonReview(stdout io.Reader, hash string, release func() error) (report, model string, err error) {
	limited := &io.LimitedReader{R: stdout, N: neonStreamLimit + 1}
	scan := bufio.NewScanner(limited)
	scan.Buffer(make([]byte, 4096), neonEventLimit+2) // allow a full event followed by CRLF
	var id string
	terminal := false
	for scan.Scan() {
		// A limited reader can end mid-record. Report the true failure before
		// attempting to decode a partial JSON object as a stream event.
		if limited.N == 0 {
			return "", model, errors.New("agy stream exceeded its total byte limit")
		}
		line := scan.Bytes()
		if len(line) > neonEventLimit {
			return "", model, errors.New("agy stream event exceeded its byte limit")
		}
		if len(line) == 0 {
			continue
		}
		var ev neonReviewEvent
		if json.Unmarshal(line, &ev) != nil || terminal {
			return "", model, errors.New("invalid or trailing agy stream event")
		}
		switch ev.Event {
		case "init":
			if id != "" || ev.ID == "" || len(ev.ID) > 256 {
				return "", model, errors.New("invalid or duplicate agy initialization")
			}
			model = ev.Init.Model
			if len(model) > 128 || strings.ContainsAny(model, "\r\n\x00") {
				model = "unrecognized"
			}
			if model != NeonHighModel && model != "Gemini 4 Neon (High)" {
				return "", model, errors.New("agy did not select direct Neon High")
			}
			// agy versions report either the model id or its official display name.
			// Publish one stable identity for the review journal and live check.
			model = NeonHighModel
			id = ev.ID
			if err = release(); err != nil {
				return "", model, fmt.Errorf("send agy review input: %w", err)
			}
		case "step_update":
			if id == "" || ev.Step.ID != id {
				return "", model, errors.New("agy step belongs to an unexpected conversation")
			}
		case "result":
			if ev.Result.Status != "SUCCESS" {
				if reason := neonReason(ev.Result.Error); reason != "" {
					return "", model, fmt.Errorf("agy %s", reason)
				}
				return "", model, errors.New("agy returned an unsuccessful review")
			}
			if id == "" || ev.Result.ID != id {
				return "", model, errors.New("agy result belongs to an unexpected conversation")
			}
			// agy omits finished_reason on normal completion. A nonempty value
			// (including print_timeout or interrupted) denotes an early result.
			if ev.Result.Finish != "" {
				return "", model, errors.New("agy returned an incomplete result")
			}
			raw := strings.TrimSpace(ev.Result.Response)
			preceding, bound := strings.CutSuffix(raw, "\nReview input: "+hash)
			if !bound || strings.TrimSpace(preceding) == "" {
				return "", model, errors.New("agy review is missing the expected input identity or report")
			}
			report = Redact(strings.TrimSpace(preceding))
			if len(report) > NeonReportLimit {
				return "", model, errors.New("agy review exceeded the report limit")
			}
			terminal = true
		default:
			return "", model, errors.New("unrecognized agy stream event")
		}
	}
	if limited.N == 0 {
		return "", model, errors.New("agy stream exceeded its total byte limit")
	}
	if errors.Is(scan.Err(), bufio.ErrTooLong) {
		return "", model, errors.New("agy stream event exceeded its byte limit")
	}
	if scan.Err() != nil {
		return "", model, errors.New("agy stream could not be read to completion")
	}
	if !terminal {
		return "", model, fmt.Errorf("agy stream ended without a result: %w", io.EOF)
	}
	return report, model, nil
}
