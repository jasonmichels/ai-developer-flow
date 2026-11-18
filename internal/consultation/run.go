package consultation

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"

	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

const invocationLimit = 15 * time.Minute

var answerSchema = json.RawMessage(`{"type":"object","additionalProperties":false,"required":["input_hash","answer","evidence","limitations"],"properties":{"input_hash":{"type":"string"},"answer":{"type":"string"},"evidence":{"type":"array","items":{"type":"string"}},"limitations":{"type":"array","items":{"type":"string"}}}}`)

func (s *Service) run(id string, a Attempt, releaseJob func()) {
	defer s.wg.Done()
	defer releaseJob()
	ctx, cancel := context.WithTimeout(s.ctx, invocationLimit)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				var status string
				err := s.db.QueryRowContext(ctx, "SELECT status FROM consultations WHERE id=?", id).Scan(&status)
				if err != nil || status != "running" {
					cancel()
					return
				}
			}
		}
	}()
	defer func() { cancel(); <-stopped }()
	if err := workspace.VerifyReviewBundle(ctx, a.Bundle); err != nil {
		s.finish(id, a, runner.Result{LaunchState: runner.LaunchNotStarted, ExitCode: -1}, nil, err)
		return
	}
	result, err := s.reviewer.Run(ctx, runner.Request{
		Provider: "claude", Role: "consultation", ReadOnly: true, CWD: a.Bundle.Path,
		Prompt: consultationPrompt + a.InputHash, Schema: answerSchema,
		Timeout: invocationLimit, OutputLimit: runner.DefaultOutputLimit,
		BeforeStart: func() (func(), error) {
			if err := workspace.VerifyReviewBundle(ctx, a.Bundle); err != nil {
				return nil, err
			}
			release, err := s.lock(ctx, "state-"+id)
			if err != nil {
				return nil, err
			}
			r, err := s.load(ctx, id)
			if err == nil && (ctx.Err() != nil || r.Status != "running" || !lastIs(r, a)) {
				err = context.Canceled
			}
			if err != nil {
				release()
				return nil, err
			}
			return release, nil
		},
		OnStarted: func() error { return s.started(id, a) },
	})
	var answer *Answer
	if err == nil {
		if !result.Completed || result.ExitCode != 0 || result.LaunchState != runner.LaunchStarted || result.Canceled || result.Truncated || result.TimedOut {
			err = invalid("Claude did not return a complete answer")
		} else if err = workspace.VerifyReviewBundle(ctx, a.Bundle); err == nil {
			answer, err = parseAnswer(result.Output, a.InputHash)
		}
	}
	s.finish(id, a, result, answer, err)
}

func lastIs(r Record, a Attempt) bool {
	latest := r.Attempts[len(r.Attempts)-1]
	return latest.Number == a.Number && latest.RequestID == a.RequestID && latest.InputHash == a.InputHash
}

func (s *Service) started(id string, attempt Attempt) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	release, err := s.lock(ctx, "state-"+id)
	if err != nil {
		return err
	}
	defer release()
	r, err := s.load(ctx, id)
	if err != nil {
		return err
	}
	if !lastIs(r, attempt) {
		return ErrConflict
	}
	r.Attempts[len(r.Attempts)-1].LaunchState = runner.LaunchStarted
	if err = s.save(ctx, &r, false); err != nil {
		return err
	}
	if r.Status != "running" {
		return context.Canceled
	}
	return nil
}

func (s *Service) finish(id string, attempt Attempt, result runner.Result, answer *Answer, runErr error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	release, err := s.lock(ctx, "state-"+id)
	if err != nil {
		return
	}
	defer release()
	r, err := s.load(ctx, id)
	if err != nil || !lastIs(r, attempt) {
		return
	}
	a := &r.Attempts[len(r.Attempts)-1]
	if a.LaunchState != runner.LaunchStarted {
		switch result.LaunchState {
		case runner.LaunchStarted, runner.LaunchNotStarted:
			a.LaunchState = result.LaunchState
		default:
			a.LaunchState = "unknown"
		}
	}
	a.Run = &requirements.Provenance{
		Provider: "claude", CLIPath: result.CLIPath, Version: result.Version,
		StartedAt: result.StartedAt, Duration: result.Duration, ExitCode: result.ExitCode,
		Completed: result.Completed, TimedOut: result.TimedOut, Canceled: result.Canceled,
		Truncated: result.Truncated, Enforcement: result.Enforcement,
	}
	if r.Status == "running" {
		now := time.Now().UTC()
		a.FinishedAt = &now
		switch {
		case s.ctx.Err() != nil:
			a.Status, a.Error = "interrupted", "Consultation owner stopped. Explicit continuation is required."
		case runErr != nil:
			a.Status, a.Error = "failed", cleanError(runErr)
		case answer == nil:
			a.Status, a.Error = "failed", "No valid Claude answer was returned."
		default:
			body, err := json.Marshal(answer)
			if err == nil && len(body) > runner.DefaultOutputLimit {
				err = invalid("redacted answer exceeds the output limit")
			}
			if err == nil {
				a.AnswerArtifact, err = s.artifact(id, "answer", string(body))
			}
			if err != nil {
				a.Status, a.Error = "failed", cleanError(err)
			} else {
				a.Status, a.AnswerHash = "completed", digest(string(body))
			}
		}
	}
	// Canceled control and retained usage take precedence over a late answer.
	// If a write fails, recovering status keeps the unresolved reservation.
	_ = s.save(ctx, &r, false)
}

func (s *Service) readAnswer(id string, a Attempt) (*Answer, error) {
	body, err := s.readArtifact(id, "answer", a.AnswerArtifact, a.AnswerHash, runner.DefaultOutputLimit)
	if err != nil {
		return nil, err
	}
	return parseAnswer(body, a.InputHash)
}

func parseAnswer(body, inputHash string) (*Answer, error) {
	if len(body) > runner.DefaultOutputLimit {
		return nil, invalid("Claude answer exceeds the output limit")
	}
	d := json.NewDecoder(strings.NewReader(body))
	t, err := d.Token()
	if err != nil || t != json.Delim('{') {
		return nil, invalid("Claude answer must be a JSON object")
	}
	a := &Answer{}
	seen := make(map[string]bool, 4)
	for d.More() {
		key, err := d.Token()
		if err != nil {
			return nil, err
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return nil, invalid("Claude answer contains a duplicate or invalid field")
		}
		seen[name] = true
		switch name {
		case "input_hash":
			err = d.Decode(&a.InputHash)
		case "answer":
			err = d.Decode(&a.Answer)
		case "evidence":
			a.Evidence, err = decodeStrings(d)
		case "limitations":
			a.Limitations, err = decodeStrings(d)
		default:
			return nil, invalid("Claude answer contains an unexpected field")
		}
		if err != nil {
			return nil, err
		}
	}
	t, err = d.Token()
	if err != nil || t != json.Delim('}') {
		return nil, invalid("Claude answer is incomplete")
	}
	if _, err = d.Token(); !errors.Is(err, io.EOF) {
		return nil, invalid("Claude answer contains trailing data")
	}
	if a.InputHash != inputHash || strings.TrimSpace(a.Answer) == "" || a.Evidence == nil || a.Limitations == nil {
		return nil, invalid("Claude answer lacks the exact input identity or required fields")
	}
	a.Answer = runner.Redact(a.Answer)
	for _, fields := range [][]string{a.Evidence, a.Limitations} {
		for i := range fields {
			fields[i] = runner.Redact(fields[i])
		}
	}
	return a, nil
}

func decodeStrings(d *json.Decoder) ([]string, error) {
	var values []*string
	if err := d.Decode(&values); err != nil {
		return nil, err
	}
	if values == nil {
		return nil, invalid("Claude answer requires arrays of strings")
	}
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value == nil {
			return nil, invalid("Claude answer requires arrays of strings")
		}
		result = append(result, *value)
	}
	return result, nil
}
