package workflowcatalog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"modernc.org/sqlite"
	"modernc.org/sqlite/lib"
)

var ErrConflict = errors.New("workflow or requirements state changed; read the current workflow status")

func writeError(err error) error {
	var sqliteError *sqlite.Error
	if errors.As(err, &sqliteError) {
		// SQLite uses extended result codes for concurrent snapshot conflicts.
		code := sqliteError.Code() & 0xff
		if code == sqlite3.SQLITE_BUSY || code == sqlite3.SQLITE_LOCKED {
			return ErrConflict
		}
	}
	return err
}

type Service struct {
	db   *sql.DB
	conn *sql.Conn
	mu   sync.Mutex
}

// Open projects metadata directly from the versioned native stage stores.
// Attaching them read-only means older records need no catalog backfill, and
// discovery cannot run stage recovery or change a saved review.
func Open(dataRoot string) (*Service, error) {
	root, err := filepath.Abs(dataRoot)
	if err != nil {
		return nil, err
	}
	root, err = filepath.EvalSymlinks(root)
	if err != nil {
		return nil, err
	}
	dir := filepath.Join(root, "workflow")
	if err = os.Mkdir(dir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil || !st.IsDir() || st.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("workflow catalog directory must be a private regular directory")
	}
	if err = os.Chmod(dir, 0700); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "catalog.db")
	if st, e := os.Lstat(path); e == nil && !st.Mode().IsRegular() {
		return nil, errors.New("workflow catalog database must be a regular file")
	} else if e != nil && !errors.Is(e, os.ErrNotExist) {
		return nil, e
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	err = errors.Join(f.Chmod(0600), f.Close())
	if err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite", sqliteURI(path, "rw"))
	if err != nil {
		return nil, err
	}
	// ATTACH is connection-local. Pin the connection and serialize queries
	// so an ordinary read cannot accidentally run in another request's tx.
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	ready := false
	defer func() {
		if !ready {
			_ = conn.Close()
			_ = db.Close()
		}
	}()
	for _, command := range []string{
		"PRAGMA journal_mode=WAL", "PRAGMA busy_timeout=5000",
		`CREATE TABLE IF NOT EXISTS intents (
			requirements_root TEXT PRIMARY KEY, revision INTEGER NOT NULL,
			title TEXT NOT NULL, stop_after TEXT NOT NULL, paused INTEGER NOT NULL,
			updated_at TEXT NOT NULL, document BLOB NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS intent_history (
			requirements_root TEXT NOT NULL, revision INTEGER NOT NULL,
			request_id TEXT NOT NULL, request_hash TEXT NOT NULL,
			document BLOB NOT NULL, PRIMARY KEY (requirements_root, revision),
			UNIQUE (requirements_root, request_id))`,
	} {
		if _, err = conn.ExecContext(ctx, command); err != nil {
			return nil, err
		}
	}
	for _, stage := range []struct{ alias, relativePath string }{
		{"req", "requirements.db"},
		{"plan", "planning/plans.db"},
		{"impl", "implementation/implementations.db"},
	} {
		file := filepath.Join(root, filepath.FromSlash(stage.relativePath))
		info, e := os.Lstat(file)
		if e != nil || !info.Mode().IsRegular() {
			return nil, fmt.Errorf("workflow catalog cannot read native %s database", stage.alias)
		}
		if _, e = conn.ExecContext(ctx, "ATTACH DATABASE ? AS "+stage.alias, sqliteURI(file, "ro")); e != nil {
			return nil, fmt.Errorf("attach native %s database: %w", stage.alias, e)
		}
	}
	ready = true
	return &Service{db: db, conn: conn}, nil
}

func sqliteURI(path, mode string) string {
	return (&url.URL{Scheme: "file", Path: path, RawQuery: "mode=" + mode}).String()
}

func (s *Service) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return errors.Join(s.conn.Close(), s.db.Close())
}

func canonicalProject(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	if !filepath.IsAbs(path) {
		return "", errors.New("repository_path must be an absolute project directory")
	}
	p, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", fmt.Errorf("resolve repository_path: %w", err)
	}
	info, err := os.Stat(p)
	if err != nil || !info.IsDir() {
		return "", errors.New("repository_path must be an existing project directory")
	}
	return p, nil
}

func validID(id string) bool { return len(id) == 32 && strings.Trim(id, "0123456789abcdef") == "" }

// The ancestry is authoritative only when both ends of each link agree.
// Requirements revisions are immutable IDs. Their mutable metadata revision
// is used for compare-and-set, independently of the saved scope identity.
const requirementQuery = `WITH RECURSIVE ancestry(id, previous_id, depth) AS (
	SELECT id, coalesce(json_extract(document, '$.previous_id'), ''), 0
	FROM req.requirements_reviews
	WHERE id = ? AND coalesce(json_extract(document, '$.superseded_by'), '') = '' AND status <> 'superseded'
	UNION ALL
	SELECT p.id, coalesce(json_extract(p.document, '$.previous_id'), ''), a.depth + 1
	FROM ancestry a JOIN req.requirements_reviews p ON p.id = a.previous_id
	WHERE json_extract(p.document, '$.superseded_by') = a.id AND a.depth < 256
)
SELECT a.id, r.id, r.revision, coalesce(json_extract(r.document, '$.repository_path'), ''),
	coalesce(json_extract(r.document, '$.context_hash'), ''), coalesce(json_extract(r.document, '$.snapshot.hash'), '')
FROM ancestry a JOIN req.requirements_reviews r ON r.id = ?
WHERE a.previous_id = ''`

type requirementKey struct {
	Root, ID, Project, ContextHash, SnapshotHash string
	Revision                                     int64
}

type rowReader interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func lookupRequirement(ctx context.Context, db rowReader, id, project string) (requirementKey, error) {
	var key requirementKey
	if !validID(id) {
		return key, errors.New("invalid requirements ID")
	}
	err := db.QueryRowContext(ctx, requirementQuery, id, id).Scan(&key.Root, &key.ID, &key.Revision, &key.Project, &key.ContextHash, &key.SnapshotHash)
	if errors.Is(err, sql.ErrNoRows) {
		return key, errors.New("current requirements record or lineage not found; find the current task")
	}
	if err != nil {
		return key, err
	}
	if key.Project != project {
		return key, errors.New("selected requirements belong to a different project; use their exact repository_path")
	}
	return key, nil
}
