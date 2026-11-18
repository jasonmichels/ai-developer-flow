package workflowcatalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode"

	"developeragent/internal/runner"
)

type savedIntent struct {
	Intent
	Action       string `json:"action"`
	ContextHash  string `json:"context_hash"`
	SnapshotHash string `json:"snapshot_hash"`
}

func (s *Service) Status(ctx context.Context, in StatusInput) (Intent, error) {
	project, err := canonicalProject(in.RepositoryPath)
	if err != nil {
		return Intent{}, err
	}
	// Read the source record and its checkpoint in one SQLite snapshot.
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.conn.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return Intent{}, err
	}
	defer tx.Rollback()
	key, err := lookupRequirement(ctx, tx, in.RequirementsID, project)
	if err != nil {
		return Intent{}, err
	}
	record, err := lookupIntent(ctx, tx, key.Root)
	if err != nil {
		return Intent{}, err
	}
	return visibleIntent(record, key), nil
}

func lookupIntent(ctx context.Context, db rowReader, root string) (savedIntent, error) {
	var r savedIntent
	var raw []byte
	err := db.QueryRowContext(ctx, "SELECT document FROM intents WHERE requirements_root = ?", root).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	return r, json.Unmarshal(raw, &r)
}

func (r savedIntent) matches(key requirementKey) bool {
	return r.RequirementsID == key.ID && r.RepositoryPath == key.Project &&
		validHash(key.ContextHash) && r.ContextHash == key.ContextHash &&
		validHash(key.SnapshotHash) && r.SnapshotHash == key.SnapshotHash
}

func validHash(hash string) bool {
	return len(hash) == 64 && strings.Trim(hash, "0123456789abcdef") == ""
}

func visibleIntent(r savedIntent, key requirementKey) Intent {
	out := r.Intent
	out.RequirementsRoot, out.RequirementsID = key.Root, key.ID
	out.RequirementsRevision, out.RepositoryPath = key.Revision, key.Project
	out.AuthorizationCurrent, out.Reason = false, ""
	if out.StopAfter == "" {
		out.StopAfter = "plan"
	}
	switch {
	case r.Revision > 0 && !r.matches(key):
		out.LastInstruction = ""
		out.Reason = "Saved intent is for a different requirements input or project."
	case out.Paused:
		out.Reason = "Workflow is paused."
	case out.StopAfter != "handoff":
		out.Reason = "Requested stopping point is before implementation."
	case key.Project == "":
		out.Reason = "Implementation requires a bound project."
	case out.ImplementationInstruction == "":
		out.Reason = "No current explicit implementation authorization is saved."
	default:
		out.AuthorizationCurrent = true
	}
	if !out.AuthorizationCurrent {
		out.ImplementationInstruction = ""
	}
	return out
}

func (s *Service) RecordIntent(ctx context.Context, in RecordIntentInput) (Intent, error) {
	var out Intent
	if in.ExpectedRevision < 0 || in.RequirementsRevision < 1 || len(in.RequestID) > 128 ||
		strings.TrimSpace(in.RequestID) == "" || strings.TrimSpace(in.RequestID) != in.RequestID {
		return out, errors.New("current requirements_revision, nonnegative expected_revision, and bounded request_id are required")
	}
	if strings.TrimSpace(in.UserInstruction) == "" || len(in.UserInstruction) > 64<<10 {
		return out, errors.New("quote the actual user instruction, no longer than 64 KiB")
	}
	if runner.Redact(in.UserInstruction) != in.UserInstruction {
		return out, errors.New("remove credentials from the quoted instruction before saving it")
	}
	if len(in.Title) > 256 {
		return out, errors.New("workflow title exceeds 256 bytes")
	}
	in.Title = cleanTitle(in.Title)
	if in.StopAfter != "" && in.StopAfter != "requirements" && in.StopAfter != "plan" && in.StopAfter != "handoff" {
		return out, errors.New("stop_after must be requirements, plan, or handoff")
	}
	switch in.Action {
	case "configure", "authorize", "pause", "resume", "revoke":
	default:
		return out, errors.New("action must be configure, authorize, pause, resume, or revoke")
	}
	project, err := canonicalProject(in.RepositoryPath)
	if err != nil {
		return out, err
	}
	in.RepositoryPath = project
	requestHash := fingerprint(in)
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.conn.BeginTx(ctx, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	key, err := lookupRequirement(ctx, tx, in.RequirementsID, project)
	if err != nil {
		return out, err
	}
	record, err := lookupIntent(ctx, tx, key.Root)
	if err != nil {
		return out, err
	}
	var previousHash string
	err = tx.QueryRowContext(ctx, `SELECT request_hash FROM intent_history
		WHERE requirements_root = ? AND request_id = ?`, key.Root, in.RequestID).Scan(&previousHash)
	if err == nil {
		if previousHash != requestHash {
			return out, errors.New("request_id was already used with different intent")
		}
		return visibleIntent(record, key), nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	if key.Revision != in.RequirementsRevision || record.Revision != in.ExpectedRevision {
		return out, ErrConflict
	}
	if !record.matches(key) {
		record.ImplementationInstruction = ""
	}
	record.RequirementsRoot, record.RequirementsID = key.Root, key.ID
	record.RequirementsRevision, record.RepositoryPath = key.Revision, key.Project
	record.ContextHash, record.SnapshotHash = key.ContextHash, key.SnapshotHash
	if in.Title != "" {
		record.Title = in.Title
	}
	if in.StopAfter != "" {
		record.StopAfter = in.StopAfter
	} else if record.StopAfter == "" {
		record.StopAfter = "plan"
	}
	if record.StopAfter != "handoff" {
		record.ImplementationInstruction = ""
	}
	switch in.Action {
	case "authorize":
		if project == "" || record.StopAfter != "handoff" || !record.matches(key) {
			return out, errors.New("implementation authorization requires a bound project, complete requirements identity, and stop_after handoff")
		}
		record.ImplementationInstruction = in.UserInstruction
	case "pause":
		record.Paused = true
	case "resume":
		record.Paused = false
	case "revoke":
		record.ImplementationInstruction = ""
		record.Paused = true
	}
	record.LastInstruction = in.UserInstruction
	record.Action = in.Action
	record.Revision++
	record.UpdatedAt = time.Now().UTC()
	if err = saveIntent(ctx, tx, record, in, requestHash); err != nil {
		return out, writeError(err)
	}
	if err = tx.Commit(); err != nil {
		return out, writeError(err)
	}
	return visibleIntent(record, key), nil
}

func saveIntent(ctx context.Context, tx *sql.Tx, r savedIntent, in RecordIntentInput, requestHash string) error {
	body, err := json.Marshal(r)
	if err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO intents
		(requirements_root, revision, title, stop_after, paused, updated_at, document)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(requirements_root) DO UPDATE SET revision=excluded.revision, title=excluded.title,
			stop_after=excluded.stop_after, paused=excluded.paused, updated_at=excluded.updated_at, document=excluded.document
		WHERE intents.revision = ?`,
		r.RequirementsRoot, r.Revision, r.Title, r.StopAfter, r.Paused, r.UpdatedAt.Format(time.RFC3339Nano), body, in.ExpectedRevision)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n != 1 {
		return ErrConflict
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO intent_history
		(requirements_root, revision, request_id, request_hash, document) VALUES (?, ?, ?, ?, ?)`,
		r.RequirementsRoot, r.Revision, in.RequestID, requestHash, body)
	return err
}

func cleanTitle(title string) string {
	return runner.Redact(strings.Join(strings.FieldsFunc(title, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r)
	}), " "))
}
