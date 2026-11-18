package store

import (
	"crypto/sha256"
	"database/sql"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"developeragent/internal/model"
	_ "modernc.org/sqlite"
)

//go:embed schema.sql
var schema string

var ErrConflict = errors.New("record changed; refresh and review the latest version")

type Store struct{ db *sql.DB }

func Open(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	f.Close()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	for _, q := range []string{"PRAGMA journal_mode=WAL", "PRAGMA foreign_keys=ON", "PRAGMA busy_timeout=5000", schema} {
		if _, err = db.Exec(q); err != nil {
			db.Close()
			return nil, err
		}
	}
	return &Store{db: db}, nil
}
func (s *Store) Close() error { return s.db.Close() }
func Hash(v any) string {
	b, _ := json.Marshal(v)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func Artifact(taskID, kind string, v any) model.Artifact {
	b, _ := json.MarshalIndent(v, "", "  ")
	return model.Artifact{TaskID: taskID, Kind: kind, Hash: Hash(v), Content: string(b), CreatedAt: time.Now().UTC()}
}

func (s *Store) Create(t model.Task, artifacts ...model.Artifact) error {
	t.Revision = 1
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO tasks VALUES(?,?,?)", t.ID, 1, b); err != nil {
		return err
	}
	if err = appendArtifacts(tx, artifacts); err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO events(task_id,at,actor,from_state,to_state,message) VALUES(?,?,?,?,?,?)", t.ID, t.CreatedAt.Format(time.RFC3339Nano), "human", "", t.State, "Task created; no execution authorized")
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) Save(t *model.Task, from model.State, actor, message string, decision *model.Decision, artifacts ...model.Artifact) error {
	old := t.Revision
	t.Revision++
	t.UpdatedAt = time.Now().UTC()
	b, err := json.Marshal(t)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	r, err := tx.Exec("UPDATE tasks SET revision=?,document=? WHERE id=? AND revision=?", t.Revision, b, t.ID, old)
	if err != nil {
		return err
	}
	n, _ := r.RowsAffected()
	if n != 1 {
		t.Revision = old
		return ErrConflict
	}
	if _, err = tx.Exec("INSERT INTO events(task_id,at,actor,from_state,to_state,message) VALUES(?,?,?,?,?,?)", t.ID, t.UpdatedAt.Format(time.RFC3339Nano), actor, from, t.State, message); err != nil {
		return err
	}
	if decision != nil {
		_, err = tx.Exec("INSERT INTO decisions(task_id,kind,artifact_hash,actor,rationale,at) VALUES(?,?,?,?,?,?)", t.ID, decision.Kind, decision.ArtifactHash, "human", decision.Rationale, t.UpdatedAt.Format(time.RFC3339Nano))
		if err != nil {
			return err
		}
	}
	if err = appendArtifacts(tx, artifacts); err != nil {
		return err
	}
	return tx.Commit()
}
func appendArtifacts(tx *sql.Tx, artifacts []model.Artifact) error {
	for _, a := range artifacts {
		if _, err := tx.Exec("INSERT OR IGNORE INTO artifacts VALUES(?,?,?,?,?)", a.TaskID, a.Hash, a.Kind, a.Content, a.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return nil
}
func (s *Store) Task(id string) (model.Task, error) {
	var t model.Task
	var b []byte
	err := s.db.QueryRow("SELECT document FROM tasks WHERE id=?", id).Scan(&b)
	if err != nil {
		return t, err
	}
	err = json.Unmarshal(b, &t)
	return t, err
}
func (s *Store) Tasks() ([]model.Task, error) {
	rows, err := s.db.Query("SELECT document FROM tasks ORDER BY rowid DESC")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ts := []model.Task{}
	for rows.Next() {
		var b []byte
		var t model.Task
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &t); err != nil {
			return nil, err
		}
		ts = append(ts, t)
	}
	return ts, rows.Err()
}
func (s *Store) Repository(id string) (model.Repository, error) {
	var r model.Repository
	var b []byte
	err := s.db.QueryRow("SELECT document FROM repositories WHERE id=?", id).Scan(&b)
	if err != nil {
		return r, err
	}
	err = json.Unmarshal(b, &r)
	return r, err
}
func (s *Store) Repositories() ([]model.Repository, error) {
	rows, err := s.db.Query("SELECT document FROM repositories ORDER BY id")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	rs := []model.Repository{}
	for rows.Next() {
		var b []byte
		var r model.Repository
		if err = rows.Scan(&b); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(b, &r); err != nil {
			return nil, err
		}
		rs = append(rs, r)
	}
	return rs, rows.Err()
}
func (s *Store) AddRepository(r model.Repository) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO repositories VALUES(?,?)", r.ID, b)
	return err
}
func (s *Store) Settings() (model.Settings, error) {
	v := model.DefaultSettings()
	var b []byte
	err := s.db.QueryRow("SELECT document FROM settings WHERE id=1").Scan(&b)
	if errors.Is(err, sql.ErrNoRows) {
		return v, nil
	}
	if err != nil {
		return v, err
	}
	err = json.Unmarshal(b, &v)
	return v, err
}
func (s *Store) Configure(v model.Settings) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO settings VALUES(1,?) ON CONFLICT(id) DO UPDATE SET document=excluded.document", b)
	return err
}
func (s *Store) Detail(id string) (model.TaskDetail, error) {
	t, err := s.Task(id)
	if err != nil {
		return model.TaskDetail{}, err
	}
	r, err := s.Repository(t.RepositoryID)
	if err != nil {
		return model.TaskDetail{}, err
	}
	d := model.TaskDetail{Task: t, Repository: r}
	rows, err := s.db.Query("SELECT id,at,actor,from_state,to_state,message FROM events WHERE task_id=? ORDER BY id", id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var e model.Event
		var at string
		e.TaskID = id
		if err = rows.Scan(&e.ID, &at, &e.Actor, &e.From, &e.To, &e.Message); err != nil {
			rows.Close()
			return d, err
		}
		e.At, _ = time.Parse(time.RFC3339Nano, at)
		d.Events = append(d.Events, e)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, err
	}
	rows, err = s.db.Query("SELECT id,kind,artifact_hash,actor,rationale,at FROM decisions WHERE task_id=? ORDER BY id", id)
	if err != nil {
		return d, err
	}
	for rows.Next() {
		var v model.Decision
		var at string
		v.TaskID = id
		if err = rows.Scan(&v.ID, &v.Kind, &v.ArtifactHash, &v.Actor, &v.Rationale, &at); err != nil {
			rows.Close()
			return d, err
		}
		v.At, _ = time.Parse(time.RFC3339Nano, at)
		d.Decisions = append(d.Decisions, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return d, err
	}
	rows, err = s.db.Query("SELECT hash,kind,content,created_at FROM artifacts WHERE task_id=? ORDER BY rowid DESC", id)
	if err != nil {
		return d, err
	}
	defer rows.Close()
	for rows.Next() {
		var a model.Artifact
		var at string
		a.TaskID = id
		if err = rows.Scan(&a.Hash, &a.Kind, &a.Content, &at); err != nil {
			return d, err
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, at)
		d.Artifacts = append(d.Artifacts, a)
	}
	return d, rows.Err()
}

// BeginOperation is a durable at-most-once claim. An uncertain network result is
// never automatically retried; the operator must reconcile it with GitLab.
func (s *Store) BeginOperation(id, taskID string) error {
	_, err := s.db.Exec("INSERT INTO external_operations(id,task_id,status) VALUES(?,?,'pending')", id, taskID)
	if err != nil {
		return fmt.Errorf("operation already attempted; reconcile its result before retrying: %w", err)
	}
	return nil
}
func (s *Store) EndOperation(id, status, result string) error {
	_, err := s.db.Exec("UPDATE external_operations SET status=?,result=? WHERE id=?", status, result, id)
	return err
}
