package planning

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"developeragent/internal/evidence"
	"developeragent/internal/pairedreview"
	"developeragent/internal/workflowhost"
	"developeragent/internal/workspace"
	_ "modernc.org/sqlite"
)

var ErrConflict = errors.New("planning state changed; read its latest status")

type Service struct {
	workflowhost.Coordinator
	paired       *pairedreview.Manager
	db           *sql.DB
	data         string
	reviewer     Reviewer
	requirements RequirementsReader
	work         *workspace.Manager
	ctx          context.Context
	cancel       context.CancelFunc
	mu           sync.Mutex
	wg           sync.WaitGroup
	closed       bool
}

func Open(data string, reviewer Reviewer, source RequirementsReader) (*Service, error) {
	if reviewer == nil || source == nil {
		return nil, errors.New("planning requires a reviewer and requirements reader")
	}
	root, err := filepath.Abs(data)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(root, 0700); err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(root, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(root, "plans.db")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, errors.New("planning database must be a regular file")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	_ = f.Close()
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000",
		"CREATE TABLE IF NOT EXISTS plans(id TEXT PRIMARY KEY, revision INTEGER NOT NULL, requirements_root TEXT NOT NULL UNIQUE, document BLOB NOT NULL)",
		"CREATE TABLE IF NOT EXISTS plan_history(id TEXT NOT NULL, revision INTEGER NOT NULL, document BLOB NOT NULL, PRIMARY KEY(id,revision))"} {
		if _, err = db.Exec(q); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{db: db, data: root, reviewer: reviewer, requirements: source, work: workspace.New(root), ctx: ctx, cancel: cancel}
	// Ownerless work is recovered on status/next mutation. Opening another client
	// never retries a call or assumes ownership of a still-running process.
	return s, nil
}

// SetPairedReviews attaches the optional project reviewer during service setup.
func (s *Service) SetPairedReviews(m *pairedreview.Manager) error {
	s.paired = m
	return m.Register("planning", s.db)
}

func (s *Service) Close() error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil
	}
	s.closed = true
	s.cancel()
	s.mu.Unlock()
	s.wg.Wait()
	return s.db.Close()
}
func validID(id string) bool { return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == "" }
func (s *Service) load(ctx context.Context, id string) (Record, error) {
	var r Record
	if !validID(id) {
		return r, errors.New("invalid planning ID")
	}
	var b []byte
	err := s.db.QueryRowContext(ctx, "SELECT document FROM plans WHERE id=?", id).Scan(&b)
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}
func (s *Service) save(ctx context.Context, r *Record, create bool) error {
	old := r.Revision
	r.Revision++
	r.UpdatedAt = time.Now().UTC()
	decorate(r)
	if err := s.recordContractEvent(ctx, r, create); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(b) > 32<<20 {
		return errors.New("planning history exceeds 32 MiB; retained evidence was not overwritten")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if create {
		_, err = tx.ExecContext(ctx, "INSERT INTO plans VALUES(?,?,?,?)", r.ID, r.Revision, r.RequirementsRoot, b)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, "UPDATE plans SET revision=?,document=? WHERE id=? AND revision=?", r.Revision, b, r.ID, old)
		if err == nil {
			n, e := result.RowsAffected()
			if e != nil {
				return e
			}
			if n != 1 {
				return ErrConflict
			}
		}
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "INSERT INTO plan_history VALUES(?,?,?)", r.ID, r.Revision, b); err != nil {
		return err
	}
	pairedreview.Reserve(ctx, tx)
	if r.cancelAdvisories != "" {
		ctx = pairedreview.WithCancellation(ctx, "planning", r.ID, len(r.Attempts), r.cancelAdvisories)
		r.cancelAdvisories = ""
	}
	return s.paired.CommitWithCancellation(ctx, tx, s.db)
}
func (s *Service) lock(ctx context.Context, key string) (func(), error) {
	return s.work.Acquire(ctx, filepath.Join(s.data, "locks", key))
}
func (s *Service) edit(ctx context.Context, id string, fn func(*Record) error) (Record, error) {
	var r Record
	if !validID(id) {
		return r, errors.New("invalid planning ID")
	}
	release, err := s.lock(ctx, "state-"+id)
	if err != nil {
		return r, err
	}
	defer release()
	r, err = s.load(ctx, id)
	if err != nil {
		return r, err
	}
	if err = fn(&r); errors.Is(err, errReplay) {
		return r, nil
	} else if err != nil {
		return r, err
	}
	err = s.save(ctx, &r, false)
	return r, err
}
func digest(body string) string { v := sha256.Sum256([]byte(body)); return hex.EncodeToString(v[:]) }
func hash(v any) string         { b, _ := json.Marshal(v); return digest(string(b)) }
func newID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}
func (s *Service) artifact(id, kind, body string) (string, error) {
	path, err := evidence.WriteArtifact(s.data, id, kind, body)
	if errors.Is(err, evidence.ErrChanged) {
		return "", errors.New("immutable planning artifact changed")
	}
	return path, err
}

func requestOK(id string) bool { return len(id) > 0 && len(id) <= 128 && strings.TrimSpace(id) == id }
func replay(r Record, op, key string, in any) (bool, error) {
	if !requestOK(key) {
		return false, errors.New("request_id must be nonempty and at most 128 bytes")
	}
	for _, c := range r.Commands {
		if c.RequestID == key {
			if c.Operation != op || c.Hash != hash(in) {
				return false, errors.New("request_id was already used with different content or operation")
			}
			return true, nil
		}
	}
	return false, nil
}
func remember(r *Record, op, key string, in any) {
	r.Commands = append(r.Commands, Command{op, key, hash(in)})
}
func current(r Record) *PlanVersion {
	if len(r.Versions) == 0 {
		return nil
	}
	return &r.Versions[len(r.Versions)-1]
}
func decorate(r *Record) {
	r.Used = 0
	r.Uncertain = 0
	for _, a := range r.Attempts {
		if a.LaunchState != "not_started" {
			r.Used++
		}
		if a.LaunchState == "unknown" || a.LaunchState == "reserved" {
			r.Uncertain++
		}
	}
	switch r.Status {
	case "draft":
		r.NextAction = "Author or update the plan in the current chat, then submit it for Claude review."
	case "running":
		r.NextAction = "Wait for the managed review; the user may cancel it."
	case "reviewed":
		r.NextAction = "Evaluate every material finding and reconcile this exact reviewed input."
	case "agreed":
		r.NextAction = "Return the agreed plan and evidence to the user. Planning does not authorize implementation."
	case "disputed":
		r.NextAction = "Revise the plan or supply an evidence-backed response, then review within the remaining allowance."
	case "limit_reached":
		r.NextAction = "Return the plan and unresolved findings; only an explicit finite user extension permits more calls."
	case "failed", "interrupted", "canceled":
		r.NextAction = "Return the retained plan and failure/stop reason; retry or resume requires an explicit user instruction."
	case "needs_requirements":
		r.NextAction = "Return to requirements review and bind a current READY TO PLAN revision using plan_update."
	case "needs_review":
		r.NextAction = "Inspect changed inputs, update the plan/evidence or document every unrelated change, then re-evaluate."
	case "overridden":
		r.NextAction = "Return the user override separately from agent agreement; do not start implementation."
	}
}
func (s *Service) recover(ctx context.Context, r Record) (Record, error) {
	if r.Status != "running" {
		return r, nil
	}
	probe, cancel := context.WithTimeout(ctx, 10*time.Millisecond)
	defer cancel()
	release, err := s.lock(probe, "job-"+r.ID)
	if errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	defer release()
	return s.edit(ctx, r.ID, func(latest *Record) error {
		if latest.Status != "running" {
			return nil
		}
		latest.Status = "interrupted"
		latest.FreshnessReason = "control_changed"
		latest.FreshnessPaths = nil
		latest.FreshnessSourceHash = ""
		latest.eventOperation = "recovery"
		latest.RetryAllowed = false
		latest.Error = "Review owner stopped. No automatic retry; uncertain launch reservations are retained."
		if len(latest.Attempts) > 0 {
			a := &latest.Attempts[len(latest.Attempts)-1]
			a.Status = "interrupted"
			if a.LaunchState == "reserved" {
				a.LaunchState = "unknown"
			}
			a.Error = latest.Error
		}
		return nil
	})
}
func bounded(s string, n int) string {
	if len(s) > n {
		return s[:n] + " (truncated)"
	}
	return s
}
func expected(r Record, rev int64) error {
	if r.Revision != rev {
		return ErrConflict
	}
	return nil
}
func invalid(message string) error { return fmt.Errorf("planning: %s", message) }
