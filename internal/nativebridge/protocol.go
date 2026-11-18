package nativebridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"
	"strconv"
	"sync"
	"time"

	"developeragent/internal/processcontrol"
)

const maxProtocolBytes = 4 << 20

type limitedOutput struct {
	mu     sync.Mutex
	count  int
	limit  int
	cancel context.CancelFunc
}

func (w *limitedOutput) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.count += len(p)
	if w.count > w.limit {
		w.cancel()
	}
	return len(p), nil
}

type rpcClient struct {
	ctx     context.Context
	cancel  context.CancelFunc
	cmd     *exec.Cmd
	stdin   io.WriteCloser
	encoder *json.Encoder
	scanner *bufio.Scanner
	nextID  int
	read    int
}

func startClient(parent context.Context, path, cwd string) (*rpcClient, error) {
	ctx, cancel := context.WithCancel(parent)
	cmd := exec.CommandContext(ctx, path, "--no-daemon", "--disable", "hooks", "app-server", "--listen", "stdio://")
	cmd.Dir = cwd
	// Keep native authentication, session storage and other configuration.
	// SessionStart/SessionEnd hooks can execute commands without a model turn,
	// so disable hooks for this metadata-only process. This command-line
	// override never edits the user's config; their native app remains normal.
	cmd.Stderr = &limitedOutput{limit: 256 << 10, cancel: cancel}
	cmd.WaitDelay = time.Second
	processcontrol.Configure(cmd)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		cancel()
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		cancel()
		_ = stdin.Close()
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		cancel()
		_ = stdin.Close()
		_ = stdout.Close()
		return nil, fmt.Errorf("start native Codex bridge: %w", err)
	}
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 4096), maxProtocolBytes)
	return &rpcClient{ctx: ctx, cancel: cancel, cmd: cmd, stdin: stdin, encoder: json.NewEncoder(stdin), scanner: scanner}, nil
}

func (c *rpcClient) close() {
	_ = c.stdin.Close()
	done := make(chan struct{})
	go func() { _ = c.cmd.Wait(); close(done) }()
	select {
	case <-done:
	case <-time.After(time.Second):
		c.cancel()
		<-done
	}
	c.cancel()
	processcontrol.Cleanup(c.cmd)
}

func (c *rpcClient) initialize() error {
	if _, err := c.call("initialize", map[string]any{
		"clientInfo":   map[string]string{"name": "ai_engineering_lead", "title": "AI Engineering Lead", "version": "0.1.0"},
		"capabilities": map[string]bool{"experimentalApi": true},
	}); err != nil {
		return err
	}
	if err := c.encoder.Encode(map[string]any{"method": "initialized", "params": map[string]any{}}); err != nil {
		return err
	}
	// Managed policy can constrain feature overrides. Verify the effective
	// setting before creating or resuming any session, rather than assuming
	// the flag was honored. Merely reading configuration starts no session.
	raw, err := c.call("config/read", map[string]any{"includeLayers": false})
	if err != nil {
		return err
	}
	var loaded struct {
		Config struct {
			Features struct {
				Hooks *bool `json:"hooks"`
			} `json:"features"`
		} `json:"config"`
	}
	if json.Unmarshal(raw, &loaded) != nil || loaded.Config.Features.Hooks == nil || *loaded.Config.Features.Hooks {
		return errors.New("Codex metadata handoff requires hooks disabled for this process; native policy did not allow the override")
	}
	return nil
}

func (c *rpcClient) inject(threadID, text string) error {
	_, err := c.call("thread/inject_items", map[string]any{"threadId": threadID, "items": []any{
		map[string]any{"type": "message", "role": "user", "content": []any{map[string]string{"type": "input_text", "text": text}}},
	}})
	return err
}

func (c *rpcClient) call(method string, params any) (json.RawMessage, error) {
	c.nextID++
	id := c.nextID
	if err := c.encoder.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
		return nil, fmt.Errorf("write Codex %s: %w", method, err)
	}
	for c.scanner.Scan() {
		line := c.scanner.Bytes()
		c.read += len(line) + 1
		if c.read > maxProtocolBytes {
			c.cancel()
			return nil, errors.New("Codex native handoff protocol exceeded its output limit")
		}
		var msg struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Result json.RawMessage `json:"result"`
			Error  *struct {
				Code int `json:"code"`
			} `json:"error"`
		}
		if json.Unmarshal(line, &msg) != nil {
			return nil, errors.New("Codex native handoff emitted malformed JSON-RPC")
		}
		if msg.Method != "" {
			if len(msg.ID) != 0 && string(msg.ID) != "null" {
				_ = c.encoder.Encode(map[string]any{"id": msg.ID, "error": map[string]any{"code": -32601, "message": "Native handoff does not execute tools or approve actions"}})
				return nil, errors.New("Codex requested an interactive action while preparing a native handoff")
			}
			if msg.Method == "turn/started" {
				return nil, errors.New("Codex unexpectedly started a turn while preparing a native handoff")
			}
			continue
		}
		if string(msg.ID) != strconv.Itoa(id) {
			return nil, errors.New("Codex native handoff received an unexpected response ID")
		}
		if msg.Error != nil {
			return nil, fmt.Errorf("Codex rejected %s (protocol error %d)", method, msg.Error.Code)
		}
		if len(msg.Result) == 0 || string(msg.Result) == "null" {
			return nil, fmt.Errorf("Codex %s response is missing its result", method)
		}
		return msg.Result, nil
	}
	if err := c.ctx.Err(); err != nil {
		return nil, fmt.Errorf("Codex native handoff: %w", err)
	}
	if err := c.scanner.Err(); err != nil {
		return nil, fmt.Errorf("read Codex native handoff: %w", err)
	}
	return nil, fmt.Errorf("Codex closed before acknowledging %s", method)
}
