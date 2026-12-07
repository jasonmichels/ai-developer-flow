package workflow

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"developeragent/internal/model"
	"developeragent/internal/nativebridge"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

type liveAgent struct{ dataDir string }

var errAgentNotStarted = errors.New("agent did not start")

func (a liveAgent) Run(ctx context.Context, q AgentRequest) (AgentResult, error) {
	r := runner.New(runner.Config{CodexPath: q.Settings.CodexPath, ClaudePath: q.Settings.ClaudePath, DataDir: a.dataDir})
	cwd := q.CWD
	var stage *workspace.Stage
	if q.Role == "implementer" || q.Role == "rework" {
		var er error
		stage, er = workspace.New(filepath.Join(a.dataDir, "workspaces")).PrepareStage(ctx, cwd)
		if er != nil {
			return AgentResult{ExitCode: -1}, er
		}
		defer stage.Close()
		cwd = stage.Path
	}
	v, err := r.Run(ctx, runner.Request{Provider: q.Provider, Role: q.Role, CWD: cwd, Prompt: q.Prompt, Timeout: time.Duration(q.Settings.TimeoutSeconds) * time.Second, OutputLimit: q.Settings.MaxOutputBytes})
	if err != nil && v.LaunchState == runner.LaunchNotStarted {
		err = fmt.Errorf("%w: %w", errAgentNotStarted, err)
	}
	if err == nil && stage != nil {
		if q.Role == "implementer" {
			var summary struct {
				Summary string `json:"summary"`
			}
			err = decode(v.Output, &summary)
			if err == nil && summary.Summary == "" {
				err = fmt.Errorf("implementation summary missing; staged code was not published")
			}
		} else {
			var response model.FixResponse
			err = decode(v.Output, &response)
			if err == nil && response.Summary == "" {
				err = fmt.Errorf("fix summary missing; staged code was not published")
			}
		}
		if err == nil {
			err = stage.Publish(ctx)
		}
	}
	return AgentResult{Completed: v.Completed && err == nil, Output: v.Output, Stdout: v.Stdout, Stderr: v.Stderr, Version: v.Version, ExitCode: v.ExitCode, Duration: v.Duration}, err
}
func (e *Engine) UseLiveAdapters() {
	e.NativePrepare = func(ctx context.Context, provider, cwd, contextPath, prompt, title string) (model.NativeSession, error) {
		s, err := e.Settings()
		if err != nil {
			return model.NativeSession{}, err
		}
		r, err := nativebridge.Prepare(ctx, provider, cwd, contextPath, prompt, title, s.CodexPath, s.ClaudePath)
		return model.NativeSession{SessionID: r.SessionID, OpenURL: r.OpenURL, StartCommand: r.StartCommand, ResumeCommand: r.ResumeCommand}, err
	}
	e.NativeUpdate = func(ctx context.Context, provider, sessionID, prompt string) error {
		if provider != "codex" {
			return nil
		}
		s, err := e.Settings()
		if err != nil {
			return err
		}
		return nativebridge.UpdateContext(ctx, sessionID, prompt, s.CodexPath)
	}
	e.Agent = liveAgent{dataDir: e.DataDir}
	e.CheckRunner = func(ctx context.Context, cwd string, c model.Command, s model.Settings) (model.Check, error) {
		r := runner.New(runner.Config{DataDir: e.DataDir})
		stage, err := e.Workspaces.PrepareStage(ctx, cwd)
		if err != nil {
			return model.Check{Name: c.Name, Argv: c.Argv, ExitCode: -1}, err
		}
		defer stage.Close()
		v, err := r.ExecuteCheck(ctx, stage.Path, c.Argv, time.Duration(s.TimeoutSeconds)*time.Second, s.MaxOutputBytes)
		if err == nil {
			if changeErr := stage.Unchanged(ctx); changeErr != nil {
				err = changeErr
				v.ExitCode = -1
			}
		}
		return model.Check{Name: c.Name, Argv: c.Argv, ExitCode: v.ExitCode, StartedAt: v.StartedAt, DurationMS: v.Duration.Milliseconds(), Stdout: v.Stdout, Stderr: v.Stderr}, err
	}
	e.Probe = func(ctx context.Context, s model.Settings) []model.Capability {
		out := []model.Capability{}
		for _, p := range []string{"codex", "claude"} {
			path := s.CodexPath
			if p == "claude" {
				path = s.ClaudePath
			}
			c, err := runner.Probe(ctx, p, path)
			detail := "CLI flags and OS sandbox available. " + c.AuthDetail
			if err != nil {
				detail = c.Error
				if len(c.MissingFlags) > 0 {
					detail += "; missing flags: " + strings.Join(c.MissingFlags, ", ")
				}
			}
			out = append(out, model.Capability{Provider: p, Path: c.Path, Version: c.Version, Available: c.Supported && c.Authenticated, Detail: detail})
		}
		configured := os.Getenv(s.GitLabTokenEnv) != ""
		detail := "No token configured; public read access may be available. Set " + s.GitLabTokenEnv + " for private tickets and approved posts."
		if configured {
			detail = "Token environment variable is present; permissions are checked by GitLab on use. No secret is displayed."
		}
		out = append(out, model.Capability{Provider: "GitLab", Path: s.GitLabURL, Available: configured, Detail: detail})
		return out
	}
}
