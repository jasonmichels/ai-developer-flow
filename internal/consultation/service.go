package consultation

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

const (
	questionLimit = 64 << 10
	contextLimit  = 1 << 20
	maxGrant      = 100
)

func validRequestID(v string) bool {
	return v != "" && len(v) <= 128 && v == strings.TrimSpace(v) && !strings.ContainsAny(v, "\x00\r\n")
}

func validateQuestion(question, context string) error {
	if strings.TrimSpace(question) == "" || len(question) > questionLimit {
		return invalid("a question of at most 64 KiB is required")
	}
	if len(context) > contextLimit {
		return invalid("supplied context exceeds 1 MiB")
	}
	return nil
}

func (s *Service) Start(ctx context.Context, in StartInput) (Record, error) {
	if !validRequestID(in.RequestID) {
		return Record{}, invalid("request_id is required and bounded to 128 bytes")
	}
	if err := validateQuestion(in.Question, in.Context); err != nil {
		return Record{}, err
	}
	if in.Task != nil {
		if !validID(in.Task.ID) || (in.Task.Stage != "requirements" && in.Task.Stage != "plan" && in.Task.Stage != "implementation") {
			return Record{}, invalid("select a valid requirements, plan or implementation record")
		}
		if s.reader == nil {
			return Record{}, invalid("task evidence is unavailable")
		}
		if in.WorkspacePath != "" {
			return Record{}, invalid("use the selected task's workspace or start a standalone consultation")
		}
	}
	if in.Task == nil && in.WorkspacePath == "" && in.UseCurrentSource {
		return Record{}, invalid("current source requires an explicit workspace or selected task")
	}
	release, err := s.lock(ctx, "start-"+digest(in.RequestID))
	if err != nil {
		return Record{}, err
	}
	defer release()
	hash := requestHash(in)
	old, err := readRecord(s.db.QueryRowContext(ctx, "SELECT document FROM consultations WHERE start_request=?", in.RequestID))
	if err == nil {
		if _, err = replay(old, in.RequestID, hash); err != nil {
			return Record{}, err
		}
		return s.Status(ctx, old.ID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Record{}, err
	}
	id, err := newID()
	if err != nil {
		return Record{}, err
	}
	rec := Record{OriginHost: s.Lead(), ID: id, Task: in.Task, WorkspacePath: in.WorkspacePath, UseCurrentSource: in.UseCurrentSource, Allowance: 1, CreatedAt: time.Now().UTC()}
	job, err := s.lock(ctx, "job-"+id)
	if err != nil {
		return Record{}, err
	}
	return s.startAttempt(ctx, rec, job, in.RequestID, hash, in.Question, in.Context, "", 0)
}

func (s *Service) Continue(ctx context.Context, in ContinueInput) (Record, error) {
	if !validRequestID(in.RequestID) {
		return Record{}, invalid("request_id is required and bounded to 128 bytes")
	}
	if strings.TrimSpace(in.UserInstruction) == "" || len(in.UserInstruction) > questionLimit {
		return Record{}, invalid("explicit user instruction is required for a follow-up or retry")
	}
	if in.AdditionalCalls < 0 || in.AdditionalCalls > maxGrant {
		return Record{}, invalid("additional_calls must be between 0 and 100")
	}
	hash := requestHash(in)
	r, err := s.load(ctx, in.ID)
	if err != nil {
		return Record{}, err
	}
	if same, e := replay(r, in.RequestID, hash); same || e != nil {
		if e != nil {
			return Record{}, e
		}
		return s.Status(ctx, in.ID)
	}
	probe, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	job, err := s.lock(probe, "job-"+in.ID)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		latest, loadErr := s.load(ctx, in.ID)
		if loadErr == nil {
			if same, e := replay(latest, in.RequestID, hash); same || e != nil {
				return latest, e
			}
		}
		return Record{}, ErrConflict
	}
	if err != nil {
		return Record{}, err
	}
	dispatched := false
	defer func() {
		if !dispatched {
			job()
		}
	}()
	release, err := s.lock(ctx, "state-"+in.ID)
	if err != nil {
		return Record{}, err
	}
	defer release()
	r, err = s.load(ctx, in.ID)
	if err != nil {
		return Record{}, err
	}
	if same, e := replay(r, in.RequestID, hash); same || e != nil {
		return r, e
	}
	if r.Revision != in.ExpectedRevision || r.Status == "running" {
		// A crashed owner may leave a running record. Status records the
		// interruption before this command can authorize another attempt.
		return Record{}, ErrConflict
	}
	last := r.Attempts[len(r.Attempts)-1]
	question := in.Question
	retry := question == ""
	if question == "" {
		if last.Status == "completed" {
			return Record{}, invalid("a follow-up question is required after a completed consultation")
		}
		question = last.Question
	}
	content := in.Context
	if content == "" {
		content, err = s.readArtifact(r.ID, "context", last.ContextArtifact, last.ContextHash, contextLimit)
		if err != nil {
			return Record{}, err
		}
	}
	if err = validateQuestion(question, content); err != nil {
		return Record{}, err
	}
	r.UseCurrentSource = r.UseCurrentSource || in.UseCurrentSource
	grant := in.AdditionalCalls
	if grant == 0 && r.Used >= r.Allowance {
		if retry {
			return Record{}, invalid("the prior attempt spent its allowance; retry requires an explicit finite additional_calls grant")
		}
		grant = 1
	}
	if r.Allowance > int(^uint(0)>>1)-grant {
		return Record{}, invalid("allowance overflow")
	}
	r.Allowance += grant
	dispatched = true
	return s.startAttempt(ctx, r, job, in.RequestID, hash, question, content, in.UserInstruction, grant)
}

func (s *Service) startAttempt(ctx context.Context, r Record, job func(), key, hash, question, content, instruction string, grant int) (Record, error) {
	a, err := s.prepare(ctx, r, key, hash, question, content, instruction, grant)
	if err != nil {
		job()
		return Record{}, err
	}
	r.Attempts = append(r.Attempts, a)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		job()
		_ = workspace.RemoveSnapshot(a.Bundle.Path)
		return Record{}, invalid("service is closed")
	}
	if err = s.save(ctx, &r, r.Revision == 0); err != nil {
		job()
		_ = workspace.RemoveSnapshot(a.Bundle.Path)
		return Record{}, err
	}
	s.wg.Add(1)
	go s.run(r.ID, a, job)
	return r, nil
}

func (s *Service) Status(ctx context.Context, id string) (Record, error) {
	r, err := s.load(ctx, id)
	if err != nil {
		return r, err
	}
	r, err = s.recover(ctx, r)
	if err != nil || r.Status != "completed" {
		return r, err
	}
	a := r.Attempts[len(r.Attempts)-1]
	if err = workspace.VerifyReviewBundle(ctx, a.Bundle); err != nil {
		r.Freshness, r.FreshnessNote = "unavailable", "Immutable consultation input could not be verified."
		return r, nil
	}
	r.Answer, err = s.readAnswer(r.ID, a)
	if err != nil {
		r.Freshness, r.FreshnessNote = "unavailable", "Retained Claude answer could not be verified."
		return r, nil
	}
	r.Freshness, r.FreshnessNote = s.freshness(ctx, r, a)
	return r, nil
}

func (s *Service) Cancel(ctx context.Context, id string) (Record, error) {
	if !validID(id) {
		return Record{}, invalid("invalid consultation ID")
	}
	release, err := s.lock(ctx, "state-"+id)
	if err != nil {
		return Record{}, err
	}
	r, err := s.load(ctx, id)
	if err == nil && r.Status == "running" {
		a := &r.Attempts[len(r.Attempts)-1]
		now := time.Now().UTC()
		a.Status, a.Error, a.FinishedAt = "canceled", "Canceled by user", &now
		err = s.save(ctx, &r, false)
	}
	release()
	if err == nil && r.Status == "completed" {
		return s.Status(ctx, id)
	}
	return r, err
}

func (s *Service) recover(ctx context.Context, r Record) (Record, error) {
	if r.Status != "running" && r.Attempts[len(r.Attempts)-1].LaunchState != "reserved" {
		return r, nil
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	job, err := s.lock(probe, "job-"+r.ID)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return r, nil
	}
	if err != nil {
		return Record{}, err
	}
	defer job()
	release, err := s.lock(ctx, "state-"+r.ID)
	if err != nil {
		return Record{}, err
	}
	defer release()
	r, err = s.load(ctx, r.ID)
	if err != nil {
		return r, err
	}
	a := &r.Attempts[len(r.Attempts)-1]
	changed := false
	if r.Status == "running" {
		now := time.Now().UTC()
		a.Status, a.Error, a.FinishedAt = "interrupted", "Consultation owner stopped. Explicit continuation is required.", &now
		changed = true
	}
	if a.LaunchState == "reserved" {
		a.LaunchState = "unknown"
		changed = true
	}
	if changed {
		err = s.save(ctx, &r, false)
	}
	return r, err
}

func cleanError(err error) string {
	msg := runner.Redact(err.Error())
	if len(msg) > 4096 {
		return msg[:4096] + " (truncated)"
	}
	return msg
}
