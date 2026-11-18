package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"developeragent/internal/model"
)

const nativeResponseLimit = 8 << 20

// native talks only to the running workflow owner. Opening another store or
// engine here would let a terminal race the dashboard's worker and approvals.
func runNative(ctx context.Context, args []string, out, diagnostics io.Writer) error {
	f := flag.NewFlagSet("native", flag.ContinueOnError)
	f.SetOutput(diagnostics)
	data := f.String("data", ".local", "Running dashboard's private data directory")
	addr := f.String("addr", "127.0.0.1:8747", "Running dashboard's explicit loopback IP and port")
	taskID := f.String("task", "", "Task ID shown in the dashboard")
	action := f.String("action", "status", "status, takeover, prepare, return (app review), or finish (native commit decision)")
	provider := f.String("provider", "", "Native assistant for takeover: codex or claude")
	note := f.String("note", "", "For return or finish: confirm all native sessions are closed and explain the handoff")
	f.Usage = func() {
		fmt.Fprintln(diagnostics, "Usage: engineer native -task ID [-action status|takeover|prepare|return|finish] [options]")
		fmt.Fprintln(diagnostics, "Plan in the app, implement in your native assistant, return for review, then finish in the native session.")
		fmt.Fprintln(diagnostics, "This command prepares and reports handoffs; it never launches an assistant or approves scope, plans, or release.")
		f.PrintDefaults()
	}
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() != 0 {
		return errors.New("unexpected positional argument; use -action status|takeover|prepare|return|finish")
	}
	if !validNativeTaskID(*taskID) {
		return errors.New("-task must be a task ID containing only letters, digits, hyphens, or underscores")
	}
	kind, err := nativeActionKind(*action)
	if err != nil {
		return err
	}
	if *provider != "" && *provider != "codex" && *provider != "claude" {
		return errors.New("-provider must be codex or claude")
	}
	if *provider != "" && *action != "takeover" {
		return errors.New("-provider applies only to -action takeover")
	}
	if (*action == "return" || *action == "finish") && strings.TrimSpace(*note) == "" {
		return errors.New("close all native sessions first, then supply -note confirming they are closed and describing your changes")
	}
	if len(*note) > 16<<10 {
		return errors.New("-note exceeds 16 KiB")
	}
	client, err := newNativeClient(*data, *addr)
	if err != nil {
		return err
	}
	if *action == "status" {
		detail, er := client.task(ctx, *taskID)
		if er != nil {
			return er
		}
		printNativeStatus(out, detail.Task)
		return nil
	}
	request := model.Action{Kind: kind, Provider: *provider, Rationale: strings.TrimSpace(*note)}
	if *action != "takeover" {
		detail, er := client.task(ctx, *taskID)
		if er != nil {
			return er
		}
		if detail.Task.Native != nil {
			request.Hash = detail.Task.Native.ID
		}
	}
	task, err := client.action(ctx, *taskID, request)
	if err != nil {
		return err
	}
	if *action == "takeover" {
		fmt.Fprintln(out, "Waiting for the app to finish stopping its worker before preparing native control…")
		waitCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
		task, err = client.waitForControl(waitCtx, *taskID, task)
		cancel()
		if err != nil {
			return err
		}
		prepare := model.Action{Kind: "native_prepare"}
		if task.Native != nil {
			prepare.Hash = task.Native.ID
		}
		task, err = client.action(ctx, *taskID, prepare)
		if err != nil {
			return err
		}
	}
	printNativeStatus(out, task)
	return nil
}

func nativeActionKind(action string) (string, error) {
	switch action {
	case "status":
		return "", nil
	case "takeover", "prepare", "return", "finish":
		return "native_" + action, nil
	default:
		return "", errors.New("-action must be status, takeover, prepare, return, or finish; approvals remain in the dashboard")
	}
}

func validNativeTaskID(id string) bool {
	if len(id) == 0 || len(id) > 128 {
		return false
	}
	for _, c := range id {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return false
		}
	}
	return true
}

type nativeClient struct {
	baseURL      string
	token        string
	http         *http.Client
	pollInterval time.Duration
}

func newNativeClient(data, addr string) (*nativeClient, error) {
	if err := loopback(addr); err != nil {
		return nil, err
	}
	_, port, _ := net.SplitHostPort(addr)
	number, err := strconv.Atoi(port)
	if err != nil || number < 1 || number > 65535 {
		return nil, errors.New("native dashboard address must have a numeric port from 1 to 65535")
	}
	token, err := readNativeToken(filepath.Join(data, "auth-token"))
	if err != nil {
		return nil, err
	}
	// Never send the local bearer token through a configured HTTP proxy or a
	// redirect, including a redirect back to another loopback service.
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &nativeClient{
		baseURL: "http://" + addr, token: token, pollInterval: 250 * time.Millisecond,
		http: &http.Client{Transport: transport, Timeout: 40 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}, nil
}

func readNativeToken(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", errors.New("cannot read dashboard auth-token; use the running dashboard's -data directory")
	}
	if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
		return "", errors.New("auth-token must be a regular file readable only by its owner")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", errors.New("cannot open dashboard auth-token")
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return "", errors.New("dashboard auth-token changed while opening it; retry")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 {
		return "", errors.New("invalid dashboard auth-token")
	}
	token := strings.TrimSpace(string(b))
	if len(token) < 32 || len(token) > 256 || strings.ContainsAny(token, "\r\n\t ") {
		return "", errors.New("invalid dashboard auth-token")
	}
	return token, nil
}

func (c *nativeClient) task(ctx context.Context, id string) (model.TaskDetail, error) {
	var detail model.TaskDetail
	err := c.request(ctx, http.MethodGet, id, nil, &detail)
	if err == nil && detail.Task.ID != id {
		err = errors.New("dashboard returned a different task; no further action was taken")
	}
	return detail, err
}

func (c *nativeClient) action(ctx context.Context, id string, action model.Action) (model.Task, error) {
	var task model.Task
	allowed, err := nativeActionKind(strings.TrimPrefix(action.Kind, "native_"))
	if err != nil || allowed == "" || allowed != action.Kind {
		return task, errors.New("native client cannot submit this action; approvals remain in the dashboard")
	}
	err = c.request(ctx, http.MethodPost, id, &action, &task)
	if err == nil && task.ID != id {
		err = errors.New("dashboard returned a different task; inspect task status before continuing")
	}
	return task, err
}

func (c *nativeClient) request(ctx context.Context, method, id string, action *model.Action, dest any) error {
	if !validNativeTaskID(id) {
		return errors.New("invalid task ID")
	}
	path := c.baseURL + "/api/native/tasks/" + id
	var body io.Reader
	if action != nil {
		payload, err := json.Marshal(action)
		if err != nil {
			return err
		}
		body = bytes.NewReader(payload)
		path += "/actions"
	}
	req, err := http.NewRequestWithContext(ctx, method, path, body)
	if err != nil {
		return errors.New("could not create native request")
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return fmt.Errorf("cannot reach running dashboard: %s", c.cleanError(err.Error()))
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, nativeResponseLimit+1))
	if err != nil {
		return errors.New("could not read dashboard response")
	}
	if len(b) > nativeResponseLimit {
		return errors.New("dashboard response exceeds 8 MiB; inspect the task in the dashboard")
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if resp.StatusCode >= 300 && resp.StatusCode < 400 {
			return errors.New("dashboard redirected the native request; redirects are not followed")
		}
		message := c.cleanError(strings.TrimSpace(string(b)))
		if len(message) > 2048 {
			message = message[:2048] + "…"
		}
		return fmt.Errorf("dashboard rejected native request (HTTP %d): %s", resp.StatusCode, message)
	}
	if err := json.Unmarshal(b, dest); err != nil {
		return errors.New("dashboard returned invalid native JSON")
	}
	return nil
}

func (c *nativeClient) cleanError(message string) string {
	return strings.ReplaceAll(message, c.token, "[redacted]")
}

func (c *nativeClient) waitForControl(ctx context.Context, id string, task model.Task) (model.Task, error) {
	for task.State != model.NativeControl {
		if task.State != model.Pausing {
			return task, fmt.Errorf("native takeover stopped in %s: %s", task.State, task.Reason)
		}
		timer := time.NewTimer(c.pollInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return task, errors.New("native takeover is still pending; check -action status, then run -action prepare once control is native")
		case <-timer.C:
		}
		detail, err := c.task(ctx, id)
		if err != nil {
			return task, err
		}
		task = detail.Task
	}
	return task, nil
}

func printNativeStatus(out io.Writer, task model.Task) {
	finalState := task.State == model.Ready || task.State == model.Completed
	fmt.Fprintf(out, "Task: %s — %s\nState: %s\n", task.ID, task.Title, task.State)
	if task.Reason != "" {
		fmt.Fprintln(out, "Status:", task.Reason)
	}
	switch task.State {
	case model.Pausing:
		fmt.Fprintln(out, "Control: app is stopping its worker; wait before opening a native session.")
	case model.NativeControl:
		fmt.Fprintln(out, "Control: native assistant; app automation is paused.")
	default:
		fmt.Fprintln(out, "Control: app workflow and human approval gates.")
	}
	if task.Native == nil {
		if finalState {
			fmt.Fprintln(out, "Native session: not prepared. Close native sessions, then use -action finish -note 'Sessions closed; prepare the final review' for your native commit decision.")
		} else {
			fmt.Fprintln(out, "Native session: not prepared. Use -action takeover when you want to steer in Codex or Claude Code.")
		}
		return
	}
	native := task.Native
	fmt.Fprintln(out, "Assistant:", native.Provider)
	if native.CWD != "" {
		fmt.Fprintln(out, "Workspace:", native.CWD)
	}
	if native.ContextPath != "" {
		fmt.Fprintln(out, "Context:", native.ContextPath)
	}
	if native.SessionID != "" {
		fmt.Fprintln(out, "Session:", native.SessionID)
	}
	if finalState && native.FinalPreparedAt.IsZero() {
		fmt.Fprintln(out, "Close native sessions, then use -action finish -note 'Sessions closed; review the final changes' to refresh context before your native commit decision.")
		return
	}
	canOpen := task.State == model.NativeControl || finalState
	if !canOpen {
		fmt.Fprintln(out, "Native session is parked while the app owns this task. Take over before reopening it.")
		return
	}
	if native.OpenURL != "" {
		fmt.Fprintln(out, "Open:", native.OpenURL)
	}
	if native.StartCommand != "" {
		fmt.Fprintln(out, "Start command:\n"+native.StartCommand)
	}
	if native.ResumeCommand != "" {
		fmt.Fprintln(out, "Resume command (after the session has started):\n"+native.ResumeCommand)
	}
	if native.OpenURL == "" && native.StartCommand == "" && native.ResumeCommand == "" {
		fmt.Fprintln(out, "Native session: awaiting preparation; use -action prepare.")
	}
	if task.State == model.NativeControl {
		fmt.Fprintln(out, "When finished, close all native sessions and use -action return -note 'Sessions closed; describe your changes' for app review.")
	} else {
		fmt.Fprintln(out, "Final review context is refreshed. Open your native session, read the context, and decide whether to commit.")
	}
}
