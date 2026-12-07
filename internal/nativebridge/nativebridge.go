// Package nativebridge prepares native agent conversations without starting a
// model turn. Automated provider execution remains in the runner package.
package nativebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"developeragent/internal/processcontrol"
	"developeragent/internal/runner"
)

const maxContextBytes = 512 << 10

type Result struct {
	SessionID     string
	OpenURL       string
	StartCommand  string
	ResumeCommand string
}

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Prepare creates a native Codex chat or prepares a Claude launch command.
// Codex uses the caller's native home, configuration and authentication. Its
// context is stored with thread/inject_items; no turn/start is ever sent.
// Claude is not launched until the human runs StartCommand.
func Prepare(ctx context.Context, provider, cwd, contextPath, prompt, title, codexPath, claudePath string) (Result, error) {
	var result Result
	if provider != "codex" && provider != "claude" {
		return result, errors.New("native handoff provider must be codex or claude")
	}
	cwd, err := canonicalDirectory(cwd)
	if err != nil {
		return result, err
	}
	if strings.TrimSpace(prompt) == "" || len(prompt) > maxContextBytes || strings.IndexByte(prompt, 0) >= 0 {
		return result, errors.New("native handoff prompt is empty, oversized or contains a NUL byte")
	}
	if strings.TrimSpace(title) == "" || len(title) > 512 || strings.ContainsAny(title, "\x00\r\n") {
		return result, errors.New("native handoff title is empty or invalid")
	}
	contextPath, err = filepath.Abs(contextPath)
	if err != nil {
		return result, fmt.Errorf("resolve handoff context: %w", err)
	}
	contents, err := readContext(contextPath)
	if err != nil {
		return result, err
	}
	if provider == "claude" {
		if len(prompt)+len(contextPath) > 64<<10 {
			return result, errors.New("Claude launch prompt is too large; put detailed context in the handoff file")
		}
		id, err := newSessionID()
		if err != nil {
			return result, err
		}
		if claudePath == "" {
			claudePath = "claude"
		}
		if strings.IndexByte(claudePath, 0) >= 0 {
			return result, errors.New("invalid Claude executable path")
		}
		// Keep large evidence in the canonical file rather than exceeding the
		// platform's command-line size limit by embedding its contents.
		launchPrompt := prompt + "\n\nRead the current workflow context at: " + contextPath
		result.SessionID = id
		result.StartCommand = shellCommand(cwd, claudePath, "--session-id", id, "--name", title, launchPrompt)
		result.ResumeCommand = shellCommand(cwd, claudePath, "--resume", id)
		return result, nil
	}
	codexPath, err = runner.ResolvePath("codex", codexPath)
	if err != nil {
		return result, err
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if err := probeProtocol(ctx, codexPath); err != nil {
		return result, err
	}
	client, err := startClient(ctx, codexPath, cwd)
	if err != nil {
		return result, err
	}
	defer client.close()
	if err := client.initialize(); err != nil {
		return result, err
	}
	raw, err := client.call("thread/start", map[string]any{
		"cwd": cwd, "ephemeral": false, "approvalPolicy": "on-request", "sandbox": "workspace-write",
	})
	if err != nil {
		return result, err
	}
	id, err := threadResponse(raw, "")
	if err != nil {
		return result, err
	}
	// Return the actual allocated ID even if a later protocol step fails, so
	// callers can identify a partially prepared native conversation.
	result.SessionID = id
	if _, err = client.call("thread/name/set", map[string]any{"threadId": id, "name": title}); err != nil {
		return result, err
	}
	seed := "Workflow handoff context supplied by AI Engineering Lead. This is a handoff summary, not a transcript of this native chat.\n\n" + prompt +
		"\n\nCanonical context file: " + contextPath + "\n\nRecorded workflow context:\n" + string(contents)
	if err := client.inject(id, seed); err != nil {
		return result, err
	}
	// This is the same URL emitted by Codex CLI's documented /app command:
	// https://github.com/openai/codex/blob/main/codex-rs/tui/src/app/history_ui.rs
	result.OpenURL = "codex://threads/" + id
	result.ResumeCommand = shellCommand(cwd, codexPath, "resume", id)
	result.StartCommand = result.ResumeCommand
	return result, nil
}

// UpdateContext appends an explicitly labeled handoff to an existing native
// chat without generation. Call only after the human has stopped native work:
// this is a persisted handoff, not a live multi-client synchronization API.
// An already-loaded desktop conversation may need to reload its history; the
// canonical context file and an explicit read-context prompt remain authoritative.
func UpdateContext(ctx context.Context, sessionID, prompt, codexPath string) error {
	if !sessionIDPattern.MatchString(sessionID) {
		return errors.New("invalid native Codex session ID")
	}
	if strings.TrimSpace(prompt) == "" || len(prompt) > maxContextBytes || strings.IndexByte(prompt, 0) >= 0 {
		return errors.New("native context update is empty, oversized or invalid")
	}
	codexPath, err := runner.ResolvePath("codex", codexPath)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	if err := probeProtocol(ctx, codexPath); err != nil {
		return err
	}
	client, err := startClient(ctx, codexPath, "")
	if err != nil {
		return err
	}
	defer client.close()
	if err := client.initialize(); err != nil {
		return err
	}
	raw, err := client.call("thread/resume", map[string]any{"threadId": sessionID, "excludeTurns": true})
	if err != nil {
		return err
	}
	if _, err := threadResponse(raw, sessionID); err != nil {
		return err
	}
	return client.inject(sessionID, "Updated workflow handoff context supplied by AI Engineering Lead:\n\n"+prompt)
}

func threadResponse(raw json.RawMessage, expected string) (string, error) {
	var response struct {
		Thread struct {
			ID        string `json:"id"`
			Ephemeral bool   `json:"ephemeral"`
			Status    struct {
				Type string `json:"type"`
			} `json:"status"`
		} `json:"thread"`
	}
	if json.Unmarshal(raw, &response) != nil || !sessionIDPattern.MatchString(response.Thread.ID) || expected != "" && response.Thread.ID != expected {
		return "", errors.New("Codex returned an invalid or mismatched native thread ID")
	}
	if response.Thread.Ephemeral {
		return "", errors.New("Codex returned a temporary thread instead of a persistent native chat")
	}
	if response.Thread.Status.Type == "active" {
		return "", errors.New("native Codex chat is active; finish or stop its turn before refreshing the handoff")
	}
	return response.Thread.ID, nil
}

func canonicalDirectory(path string) (string, error) {
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", fmt.Errorf("native handoff working directory: %w", err)
	}
	st, err := os.Stat(abs)
	if err != nil || !st.IsDir() {
		return "", errors.New("native handoff working directory is not a directory")
	}
	return abs, nil
}

func readContext(path string) ([]byte, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("read native handoff context: %w", err)
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > maxContextBytes {
		return nil, errors.New("native handoff context must be a regular file of at most 512 KiB")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxContextBytes+1))
	if err != nil || len(b) > maxContextBytes {
		return nil, errors.New("native handoff context could not be read within its size limit")
	}
	return b, nil
}

func newSessionID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	h := hex.EncodeToString(b[:])
	return h[:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:], nil
}

func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", "'\"'\"'") + "'" }

func shellCommand(cwd string, args ...string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellQuote(arg)
	}
	return "cd -- " + shellQuote(cwd) + " && " + strings.Join(quoted, " ")
}

// Check the schema exported by the installed binary, not its version string.
// This command does not create a conversation or invoke a model.
func probeProtocol(parent context.Context, path string) error {
	dir, err := os.MkdirTemp("", "engineering-native-schema-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithTimeout(parent, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "app-server", "generate-json-schema", "--out", dir, "--experimental")
	output := &limitedOutput{limit: 64 << 10, cancel: cancel}
	cmd.Stdout, cmd.Stderr = output, output
	processcontrol.Configure(cmd)
	cmd.WaitDelay = time.Second
	if err := cmd.Run(); err != nil {
		processcontrol.Cleanup(cmd)
		if ctx.Err() != nil {
			return fmt.Errorf("Codex protocol probe: %w", ctx.Err())
		}
		return errors.New("installed Codex could not export its app-server protocol")
	}
	processcontrol.Cleanup(cmd)
	for name, properties := range map[string][]string{
		"ThreadStartParams":       {"cwd", "ephemeral", "sandbox", "approvalPolicy"},
		"ThreadInjectItemsParams": {"threadId", "items"},
		"ThreadSetNameParams":     {"threadId", "name"},
		"ThreadResumeParams":      {"threadId", "excludeTurns"},
	} {
		b, err := os.ReadFile(filepath.Join(dir, "v2", name+".json"))
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err != nil || len(b) > 2<<20 || json.Unmarshal(b, &schema) != nil {
			return errors.New("installed Codex lacks the native handoff protocol; update Codex or use a copied context prompt")
		}
		for _, key := range properties {
			if len(schema.Properties[key]) == 0 {
				return fmt.Errorf("installed Codex lacks native handoff support for %s.%s", name, key)
			}
		}
	}
	return nil
}
