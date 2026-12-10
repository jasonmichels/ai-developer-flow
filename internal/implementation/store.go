package implementation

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

var ErrConflict = errors.New("implementation state changed; read its latest status")
var errReplay = errors.New("duplicate submission")

type Service struct {
	workflowhost.Coordinator
	paired   *pairedreview.Manager
	db       *sql.DB
	data     string
	reviewer Reviewer
	plans    PlanReader
	work     *workspace.Manager
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	wg       sync.WaitGroup
	closed   bool
}

func Open(data string, reviewer Reviewer, plans PlanReader) (*Service, error) {
	if reviewer == nil || plans == nil {
		return nil, invalid("reviewer and planning contract reader are required")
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
	path := filepath.Join(root, "implementations.db")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, invalid("database must be a regular file")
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
		"CREATE TABLE IF NOT EXISTS implementations(id TEXT PRIMARY KEY, revision INTEGER NOT NULL, requirements_root TEXT NOT NULL UNIQUE, plan_id TEXT NOT NULL UNIQUE, document BLOB NOT NULL)",
		"CREATE TABLE IF NOT EXISTS implementation_history(id TEXT NOT NULL, revision INTEGER NOT NULL, document BLOB NOT NULL, PRIMARY KEY(id,revision))",
		"CREATE TABLE IF NOT EXISTS native_claims(project TEXT PRIMARY KEY, stage TEXT NOT NULL, owner TEXT NOT NULL)"} {
		if _, err = db.Exec(q); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{db: db, data: root, reviewer: reviewer, plans: plans, work: workspace.New(root), ctx: ctx, cancel: cancel}, nil
}

// SetPairedReviews attaches the optional project reviewer during service setup.
func (s *Service) SetPairedReviews(m *pairedreview.Manager) error {
	s.paired = m
	return m.Register("implementation", s.db)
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
func newID() (string, error) {
	var b [16]byte
	_, e := rand.Read(b[:])
	return hex.EncodeToString(b[:]), e
}
func digest(v string) string { h := sha256.Sum256([]byte(v)); return hex.EncodeToString(h[:]) }
func hash(v any) string      { b, _ := json.Marshal(v); return digest(string(b)) }
func invalid(v string) error { return fmt.Errorf("implementation: %s", v) }
func bounded(v string, n int) string {
	if len(v) > n {
		return v[:n] + " (truncated)"
	}
	return v
}
func requestOK(v string) bool { return v != "" && len(v) <= 128 && strings.TrimSpace(v) == v }
func expected(r Record, rev int64) error {
	if r.Revision != rev {
		return ErrConflict
	}
	return nil
}
func replay(r Record, op, key string, in any) (bool, error) {
	if !requestOK(key) {
		return false, invalid("request_id is required and bounded to 128 bytes")
	}
	for _, c := range r.Commands {
		if c.RequestID == key {
			if c.Operation != op || c.Hash != hash(in) {
				return false, invalid("request_id already used with different operation or content")
			}
			return true, nil
		}
	}
	return false, nil
}
func remember(r *Record, op, key string, in any) {
	r.Commands = append(r.Commands, Command{op, key, hash(in)})
}
func current(r Record) *Candidate {
	if len(r.Candidates) == 0 {
		return nil
	}
	return &r.Candidates[len(r.Candidates)-1]
}
func observed(r Record) workspace.Snapshot {
	if len(r.Observations) == 0 {
		return r.Baseline
	}
	return r.Observations[len(r.Observations)-1].Snapshot
}
func (s *Service) artifact(id, kind, body string) (string, error) {
	return evidence.WriteArtifact(s.data, id, kind, body)
}
func (s *Service) lock(ctx context.Context, key string) (func(), error) {
	return s.work.Acquire(ctx, filepath.Join(s.data, "locks", key))
}
func (s *Service) load(ctx context.Context, id string) (Record, error) {
	var r Record
	if !validID(id) {
		return r, invalid("invalid stage ID")
	}
	var b []byte
	err := s.db.QueryRowContext(ctx, "SELECT document FROM implementations WHERE id=?", id).Scan(&b)
	if err != nil {
		return r, err
	}
	if len(b) > 32<<20 {
		return r, invalid("stored record exceeds 32 MiB")
	}
	err = json.Unmarshal(b, &r)
	return r, err
}
func nativeOwner(r Record) (string, error) {
	owner := ""
	add := func(o string) error {
		if o == "" || owner != "" && owner != o {
			return invalid("conflicting native owners")
		}
		owner = o
		return nil
	}
	for _, o := range r.Operations {
		if o.Status == "running" {
			if e := add(o.Owner); e != nil {
				return "", e
			}
		}
	}
	for _, c := range r.Cycles {
		if c.Status == "running" {
			if e := add(c.Owner); e != nil {
				return "", e
			}
		}
	}
	return owner, nil
}
func (s *Service) save(ctx context.Context, r *Record, create bool) error {
	old := r.Revision
	r.Revision++
	r.UpdatedAt = time.Now().UTC()
	decorate(r)
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(b) > 32<<20 {
		return invalid("history exceeds 32 MiB; retained evidence was not overwritten")
	}
	owner, err := nativeOwner(*r)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if owner != "" {
		var stage, priorOwner string
		e := tx.QueryRowContext(ctx, "SELECT stage,owner FROM native_claims WHERE project=?", r.RepositoryPath).Scan(&stage, &priorOwner)
		if e == nil && (stage != r.ID || priorOwner != owner) {
			return invalid("another native operation owns this project; stop and explicitly take over")
		}
		if e != nil && !errors.Is(e, sql.ErrNoRows) {
			return e
		}
		if _, err = tx.ExecContext(ctx, "INSERT INTO native_claims(project,stage,owner) VALUES(?,?,?) ON CONFLICT(project) DO UPDATE SET stage=excluded.stage,owner=excluded.owner", r.RepositoryPath, r.ID, owner); err != nil {
			return err
		}
	} else {
		if _, err = tx.ExecContext(ctx, "DELETE FROM native_claims WHERE project=? AND stage=?", r.RepositoryPath, r.ID); err != nil {
			return err
		}
	}
	if create {
		_, err = tx.ExecContext(ctx, "INSERT INTO implementations VALUES(?,?,?,?,?)", r.ID, r.Revision, r.RequirementsRoot, r.Contract.PlanID, b)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, "UPDATE implementations SET revision=?,document=?,plan_id=? WHERE id=? AND revision=?", r.Revision, b, r.Contract.PlanID, r.ID, old)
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
	if _, err = tx.ExecContext(ctx, "INSERT INTO implementation_history VALUES(?,?,?)", r.ID, r.Revision, b); err != nil {
		return err
	}
	pairedreview.Reserve(ctx, tx)
	if r.cancelAdvisories != "" {
		ctx = pairedreview.WithCancellation(ctx, "implementation", r.ID, len(r.Attempts), r.cancelAdvisories)
		r.cancelAdvisories = ""
	}
	return s.paired.CommitWithCancellation(ctx, tx, s.db)
}
func (s *Service) edit(ctx context.Context, id string, fn func(*Record) error) (Record, error) {
	var r Record
	if !validID(id) {
		return r, invalid("invalid stage ID")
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
	switch r.Control {
	case "running":
		r.Status = "running"
	case "canceled", "failed", "interrupted":
		r.Status = r.Control
	default:
		if len(r.Blockers) > 0 && r.Status != "overridden" {
			r.Status = "blocked"
		} else if r.Status == "" || r.Status == "running" || r.Status == "blocked" {
			r.Status = "draft"
		}
		if (r.Status == "draft" || r.Status == "unresolved") && r.Used >= r.Allowance {
			r.Status = "limit_reached"
		}
	}
	switch r.Status {
	case "ready":
		r.NextAction = "Return exact candidate, checks, review history and handoff. The user decides how to commit."
	case "running":
		r.NextAction = "Wait for Claude; the user may stop managed work."
	case "reviewed":
		r.NextAction = "Evaluate the exact review and reconcile all material findings."
	case "canceled", "failed", "interrupted":
		r.NextAction = "Return retained evidence; explicit continuation is required, with native process ownership reconciled."
	case "limit_reached":
		r.NextAction = "Return outstanding evidence/findings; further review requires a finite explicit grant."
	case "overridden":
		r.NextAction = "Return the explicit human exception separately from agent agreement and verification."
	case "blocked":
		r.NextAction = "Resolve the reported blockers without overwriting user work or weakening required evidence."
	default:
		r.NextAction = "Continue authorized native work through intent/record checkpoints; capture candidate and request review within allowance."
	}
}
func (s *Service) recover(ctx context.Context, r Record) (Record, error) {
	if r.Control != "running" {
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
		if latest.Control != "running" {
			return nil
		}
		latest.Control = "interrupted"
		latest.RetryAllowed = false
		latest.EndorsedBy = ""
		latest.CodexEndorsed = ""
		latest.Error = "Review owner stopped; no automatic retry. Uncertain launch reservation retained."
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
