package consultation

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"developeragent/internal/evidence"
	"developeragent/internal/workflowhost"
	"developeragent/internal/workspace"
	_ "modernc.org/sqlite"
)

const recordLimit = 32 << 20

var ErrConflict = errors.New("consultation state changed or is still owned; read its latest status")

type Service struct {
	workflowhost.Coordinator
	db       *sql.DB
	data     string
	reviewer Reviewer
	reader   EvidenceReader
	work     *workspace.Manager
	ctx      context.Context
	cancel   context.CancelFunc
	mu       sync.Mutex
	wg       sync.WaitGroup
	closed   bool
}

func Open(dataDir string, reviewer Reviewer, reader EvidenceReader) (*Service, error) {
	if reviewer == nil {
		return nil, invalid("a Claude runner is required")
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
	path := filepath.Join(root, "consultations.db")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, invalid("database must be a regular file")
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	if err = f.Close(); err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0600); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{
		"PRAGMA journal_mode=WAL",
		"PRAGMA busy_timeout=5000",
		`CREATE TABLE IF NOT EXISTS consultations(
			id TEXT PRIMARY KEY, revision INTEGER NOT NULL,
			start_request TEXT NOT NULL UNIQUE, status TEXT NOT NULL, document BLOB NOT NULL
		)`,
	} {
		if _, err = db.Exec(q); err != nil {
			_ = db.Close()
			return nil, err
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{db: db, data: root, reviewer: reviewer, reader: reader, work: workspace.New(root), ctx: ctx, cancel: cancel}, nil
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

func validID(id string) bool {
	return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == ""
}

func newID() (string, error) {
	var b [16]byte
	_, err := rand.Read(b[:])
	return hex.EncodeToString(b[:]), err
}

func digest(v string) string {
	h := sha256.Sum256([]byte(v))
	return hex.EncodeToString(h[:])
}

func requestHash(in any) string {
	b, _ := json.Marshal(in)
	return digest(string(b))
}

func invalid(v string) error { return fmt.Errorf("consultation: %s", v) }

func (s *Service) lock(ctx context.Context, key string) (func(), error) {
	return s.work.Acquire(ctx, filepath.Join(s.data, "locks", key))
}

func (s *Service) load(ctx context.Context, id string) (Record, error) {
	if !validID(id) {
		return Record{}, invalid("invalid consultation ID")
	}
	return readRecord(s.db.QueryRowContext(ctx, "SELECT document FROM consultations WHERE id=?", id))
}

func readRecord(row *sql.Row) (Record, error) {
	var b []byte
	var rec Record
	if err := row.Scan(&b); err != nil {
		return rec, err
	}
	if len(b) > recordLimit {
		return rec, invalid("stored record exceeds 32 MiB")
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, err
	}
	if !validID(rec.ID) || len(rec.Attempts) == 0 {
		return rec, invalid("stored record is incomplete")
	}
	return rec, nil
}

// Each save occurs under its record lock. CAS also protects the durable
// revision if an older owner makes a delayed write after a restart.
func (s *Service) save(ctx context.Context, r *Record, create bool) error {
	old := r.Revision
	r.Revision++
	r.UpdatedAt = time.Now().UTC()
	decorate(r)
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(b) > recordLimit {
		return invalid("record exceeds 32 MiB")
	}
	if create {
		_, err = s.db.ExecContext(ctx, "INSERT INTO consultations VALUES(?,?,?,?,?)", r.ID, r.Revision, r.Attempts[0].RequestID, r.Status, b)
		return err
	}
	result, err := s.db.ExecContext(ctx, "UPDATE consultations SET revision=?,status=?,document=? WHERE id=? AND revision=?", r.Revision, r.Status, b, r.ID, old)
	if err != nil {
		return err
	}
	n, err := result.RowsAffected()
	if err == nil && n != 1 {
		return ErrConflict
	}
	return err
}

func decorate(r *Record) {
	r.Used, r.Uncertain = 0, 0
	for _, a := range r.Attempts {
		if a.LaunchState != "not_started" {
			r.Used++
		}
		if a.LaunchState == "unknown" || a.LaunchState == "reserved" {
			r.Uncertain++
		}
	}
	latest := r.Attempts[len(r.Attempts)-1]
	r.Status, r.Error = latest.Status, latest.Error
}

func replay(r Record, key, hash string) (bool, error) {
	for _, a := range r.Attempts {
		if a.RequestID == key {
			if a.RequestHash != hash {
				return false, invalid("request_id already used with different content")
			}
			return true, nil
		}
	}
	return false, nil
}

func (s *Service) artifact(id, kind, body string) (string, error) {
	return evidence.WriteArtifact(s.data, id, kind, body)
}

func (s *Service) readArtifact(id, kind, path, hash string, limit int64) (string, error) {
	if len(hash) != 64 || strings.Trim(hash, "0123456789abcdef") != "" ||
		path != filepath.Join(s.data, "artifacts", id, kind+"-"+hash+".md") {
		return "", invalid("artifact identity does not match")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return "", invalid("artifact must be a bounded regular file")
	}
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return "", err
	}
	if !os.SameFile(info, opened) || !opened.Mode().IsRegular() {
		return "", invalid("artifact changed while opening")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil {
		return "", err
	}
	if int64(len(b)) > limit || digest(string(b)) != hash {
		return "", invalid("artifact contents changed")
	}
	return string(b), nil
}
