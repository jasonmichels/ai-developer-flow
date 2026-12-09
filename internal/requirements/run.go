package requirements

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

var assessmentSchema = json.RawMessage(`{"type":"object","additionalProperties":false,"required":["report","gate","concerns"],"properties":{"report":{"type":"string"},"gate":{"type":"string","enum":["READY TO PLAN","PARTIALLY READY","HOLD"]},"concerns":{"type":"array","items":{"type":"object","additionalProperties":false,"required":["id","summary","evidence"],"properties":{"id":{"type":"string"},"summary":{"type":"string"},"evidence":{"type":"string"}}}}}}`)

var concernID = regexp.MustCompile(`^C[1-9][0-9]{0,5}$`)

func parseAssessment(raw string) (*Assessment, error) {
	if len(raw) > maxAssessment {
		return nil, errors.New("Claude assessment exceeds 2 MiB")
	}
	var a Assessment
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if err := d.Decode(&a); err != nil {
		return nil, fmt.Errorf("invalid Claude structured output: %w", err)
	}
	var extra any
	if err := d.Decode(&extra); err != io.EOF {
		return nil, errors.New("trailing data after Claude assessment")
	}
	if !validGate(a.Gate) || strings.TrimSpace(a.Report) == "" || a.Concerns == nil {
		return nil, errors.New("Claude output requires a report, valid gate, and concerns array")
	}
	seen := map[string]bool{}
	for _, c := range a.Concerns {
		if !concernID.MatchString(c.ID) || seen[c.ID] || strings.TrimSpace(c.Summary) == "" || strings.TrimSpace(c.Evidence) == "" {
			return nil, errors.New("Claude concerns require unique C-number IDs, summaries and evidence")
		}
		seen[c.ID] = true
	}
	return &a, nil
}

func (s *Service) verifyLiveSource(ctx context.Context, r Record) error {
	live, err := s.work.RequirementsSnapshot(ctx, r.RepositoryPath)
	if err != nil {
		return fmt.Errorf("verify live project source: %w", err)
	}
	defer workspace.RemoveSnapshot(live.Path)
	if live.Hash != r.Snapshot.Hash {
		return errors.New("project source changed since the requirements input was captured")
	}
	return nil
}

func (s *Service) run(r Record, ticket *pairedreview.Ticket, release func()) {
	defer s.wg.Done()
	defer release()
	ctx, cancel := context.WithTimeout(s.ctx, 15*time.Minute)
	defer cancel()
	monitorDone := make(chan struct{})
	monitorStopped := make(chan struct{})
	go func() {
		defer close(monitorStopped)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-monitorDone:
				return
			case <-ctx.Done():
				return
			case <-ticker.C:
				latest, err := s.load(ctx, r.ID)
				if err != nil || latest.Status != "running" {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { close(monitorDone); <-monitorStopped }()
	var result runner.Result
	var assessment *Assessment
	prompt, err := s.prompt(r, ticket != nil)
	if err == nil {
		err = workspace.VerifyRequirementsSnapshot(ctx, r.Snapshot)
	}
	project := ""
	if ticket != nil && err == nil {
		project = r.RepositoryPath
		err = s.verifyLiveSource(ctx, r)
	}
	if err != nil {
		s.paired.RejectLaunch(s.ctx, ticket, err, "Requirements review input validation failed.")
	}
	if err == nil {
		beforeStart, fallback := s.paired.GuardLaunch(s.ctx, ticket, prompt, r.Snapshot.Path, func() (func(), error) {
			lease, e := s.lockState(ctx, r.ID)
			if e != nil {
				return nil, e
			}
			latest, e := s.load(ctx, r.ID)
			if e == nil && (latest.Status != "running" || latest.SupersededBy != "") {
				e = context.Canceled
			}
			if e == nil {
				e = workspace.VerifyRequirementsSnapshot(ctx, r.Snapshot)
			}
			if e == nil && ticket != nil {
				e = s.verifyLiveSource(ctx, r)
			}
			if e != nil {
				lease()
				return nil, e
			}
			return pairedreview.HoldUntilStart(ctx, &s.mu, lease)
		})
		result, err = s.reviewer.Run(ctx, runner.Request{
			Provider: "claude", Role: "requirements-review", ReadOnly: ticket == nil, NormalProject: project,
			CWD: r.Snapshot.Path, Prompt: prompt, Schema: assessmentSchema,
			Timeout: 15 * time.Minute, OutputLimit: runner.DefaultOutputLimit, BeforeStart: beforeStart,
		})
		fallback()
	}
	if err == nil && (!result.Completed || result.ExitCode != 0 || result.TimedOut || result.Canceled || result.Truncated) {
		err = errors.New("Claude run did not complete successfully; independent review is incomplete")
	}
	if err == nil {
		err = workspace.VerifyRequirementsSnapshot(ctx, r.Snapshot)
	}
	if ticket != nil && err == nil {
		err = s.verifyLiveSource(ctx, r)
	}
	if err == nil {
		assessment, err = parseAssessment(result.Output)
	}
	if ctx.Err() != nil && err == nil {
		err = ctx.Err()
	}
	s.finish(r.ID, result, assessment, err)
}

func (s *Service) finish(id string, result runner.Result, a *Assessment, runErr error) {
	// Persist the terminal state even when the service is shutting down. Close
	// waits for this operation before closing the database.
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for attempt := 0; attempt < 5; attempt++ {
		r, err := s.load(ctx, id)
		if err != nil {
			return // An ownerless running job is recovered on the next status read.
		}
		r.Run = &Provenance{
			Provider: "claude", CLIPath: result.CLIPath, Version: result.Version,
			StartedAt: result.StartedAt, Duration: result.Duration, ExitCode: result.ExitCode,
			Completed: result.Completed, TimedOut: result.TimedOut, Canceled: result.Canceled,
			Truncated: result.Truncated, Enforcement: result.Enforcement,
		}
		if result.Enforcement == runner.NormalUserPermissions {
			r.Run.SourceCoverage = runner.NormalSourceCoverage
		}
		if r.Status == "running" {
			if s.ctx.Err() != nil {
				r.Status = "interrupted"
				r.Error = "Review service stopped before completion; no automatic retry was made."
			} else if runErr != nil {
				r.Status = "failed"
				r.Error = runner.Redact(runErr.Error())
				if result.ExitCode != 0 && strings.TrimSpace(result.Stderr) != "" {
					// CLI startup errors are often only "exit status 1". Preserve
					// a bounded diagnostic, never the stdout/result payload. Redact
					// before truncating so a cut token cannot escape redaction.
					diagnostic := result.Stderr
					if r.Context != "" {
						diagnostic = strings.ReplaceAll(diagnostic, r.Context, "[original input omitted]")
					}
					r.Error += "\nClaude stderr: " + boundedDiagnostic(strings.TrimSpace(runner.Redact(diagnostic)), 2<<10)
				}
				r.Error = boundedDiagnostic(r.Error, 4<<10)
			} else {
				r.ClaudeAssessment = a
				r.Status = "reviewed"
				r.Error = ""
				r.Artifacts.Claude, err = s.artifact(id, "claude-assessment", a.Report)
				if err != nil {
					r.Status = "failed"
					r.Error = "Could not persist Claude assessment: " + runner.Redact(err.Error())
				}
			}
		}
		if err = s.save(ctx, &r); errors.Is(err, ErrConflict) {
			continue
		}
		return
	}
}

func boundedDiagnostic(message string, limit int) string {
	const suffix = " (truncated)"
	if len(message) <= limit {
		return message
	}
	return message[:limit-len(suffix)] + suffix
}
