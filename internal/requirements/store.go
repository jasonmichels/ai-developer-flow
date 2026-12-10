package requirements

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

var ErrConflict = errors.New("review changed or was superseded; read its latest status")

type Service struct {
	workflowhost.Coordinator
	paired   *pairedreview.Manager
	db       *sql.DB
	data     string
	reviewer Reviewer
	work     *workspace.Manager
	ctx      context.Context
	cancel   context.CancelFunc
	wg       sync.WaitGroup
	mu       sync.Mutex
	closed   bool
}

// Open uses a separate database; it never starts the legacy workflow engine.
func Open(dataDir string, reviewer Reviewer) (*Service, error) {
	if reviewer == nil {
		return nil, errors.New("a Claude reviewer is required")
	}
	root, err := filepath.Abs(dataDir)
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
	path := filepath.Join(root, "requirements.db")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, errors.New("requirements database must be a regular file")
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
	for _, q := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000",
		"CREATE TABLE IF NOT EXISTS requirements_reviews(id TEXT PRIMARY KEY, revision INTEGER NOT NULL, status TEXT NOT NULL, document BLOB NOT NULL)",
		"CREATE TABLE IF NOT EXISTS requirements_history(id TEXT NOT NULL, revision INTEGER NOT NULL, document BLOB NOT NULL, PRIMARY KEY(id,revision))",
	} {
		if _, err = db.Exec(q); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	s := &Service{db: db, data: root, reviewer: reviewer, work: workspace.New(root), ctx: ctx, cancel: cancel}
	if err = s.recover(ctx); err != nil {
		cancel()
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

// SetPairedReviews attaches the optional project reviewer during service setup.
func (s *Service) SetPairedReviews(m *pairedreview.Manager) error {
	s.paired = m
	return m.Register("requirements", s.db)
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

func (s *Service) load(ctx context.Context, id string) (Record, error) {
	var r Record
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return r, errors.New("invalid review ID")
	}
	var b []byte
	if err := s.db.QueryRowContext(ctx, "SELECT document FROM requirements_reviews WHERE id=?", id).Scan(&b); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return r, errors.New("requirements review not found")
		}
		return r, err
	}
	err := json.Unmarshal(b, &r)
	return r, err
}

func saveTx(ctx context.Context, tx *sql.Tx, r *Record, create bool) error {
	old := r.Revision
	r.Revision++
	r.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if create {
		_, err = tx.ExecContext(ctx, "INSERT INTO requirements_reviews VALUES(?,?,?,?)", r.ID, r.Revision, r.Status, b)
	} else {
		var result sql.Result
		result, err = tx.ExecContext(ctx, "UPDATE requirements_reviews SET revision=?,status=?,document=? WHERE id=? AND revision=?", r.Revision, r.Status, b, r.ID, old)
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
	_, err = tx.ExecContext(ctx, "INSERT INTO requirements_history VALUES(?,?,?)", r.ID, r.Revision, b)
	return err
}

func (s *Service) save(ctx context.Context, r *Record) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = saveTx(ctx, tx, r, false); err != nil {
		return err
	}
	if r.Status == "canceled" {
		ctx = pairedreview.WithCancellation(ctx, "requirements", r.ID, 1, pairedreview.StageCanceledReason)
	}
	pairedreview.Reserve(ctx, tx)
	return s.paired.CommitWithCancellation(ctx, tx, s.db)
}

func digest(text string) string {
	h := sha256.Sum256([]byte(text))
	return hex.EncodeToString(h[:])
}

func newID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// artifact names contain their content hash and are never overwritten.
func (s *Service) artifact(id, kind, body string) (string, error) {
	path, err := evidence.WriteArtifact(s.data, id, kind, body)
	if errors.Is(err, evidence.ErrChanged) {
		return "", errors.New("immutable review artifact has changed")
	}
	return path, err
}

func contained(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// lockState is distinct from the job lease held throughout a requirements
// review. Cancellations can therefore win before process start while that job
// is still doing preflight, even when issued by a different MCP process.
func (s *Service) lockState(ctx context.Context, id string) (func(), error) {
	if len(id) != 32 || strings.Trim(id, "0123456789abcdef") != "" {
		return nil, errors.New("invalid review ID")
	}
	return s.lock(ctx, "state-"+id)
}

func (s *Service) lock(ctx context.Context, id string) (func(), error) {
	return s.work.Acquire(ctx, filepath.Join(s.data, "jobs", id))
}

// A kernel lock survives independent MCP clients, but not an owner process
// crash. Only an unlocked running job can be declared interrupted.
func (s *Service) recoverOne(ctx context.Context, r Record) (Record, error) {
	if r.Status != "running" {
		return r, nil
	}
	probe, cancel := context.WithTimeout(ctx, 5*time.Millisecond)
	defer cancel()
	release, err := s.lock(probe, r.ID)
	if errors.Is(err, context.DeadlineExceeded) {
		return r, nil
	}
	if err != nil {
		return r, err
	}
	defer release()
	r, err = s.load(ctx, r.ID)
	if err != nil || r.Status != "running" {
		return r, err
	}
	r.Status = "interrupted"
	r.Error = "Reviewer owner stopped before completion; no automatic retry was made. Start a new input revision to retry."
	if err = s.save(ctx, &r); errors.Is(err, ErrConflict) {
		return s.load(ctx, r.ID)
	}
	return r, err
}

func (s *Service) recover(ctx context.Context) error {
	rows, err := s.db.QueryContext(ctx, "SELECT document FROM requirements_reviews WHERE status='running'")
	if err != nil {
		return err
	}
	var all []Record
	for rows.Next() {
		var b []byte
		var r Record
		if err = rows.Scan(&b); err != nil {
			_ = rows.Close()
			return err
		}
		if err = json.Unmarshal(b, &r); err != nil {
			_ = rows.Close()
			return err
		}
		all = append(all, r)
	}
	err = rows.Err()
	_ = rows.Close()
	if err != nil {
		return err
	}
	for _, r := range all {
		if _, err = s.recoverOne(ctx, r); err != nil {
			return fmt.Errorf("recover requirements review: %w", err)
		}
	}
	return nil
}
