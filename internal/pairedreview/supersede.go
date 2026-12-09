package pairedreview

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"developeragent/internal/workspace"
)

const (
	SupersededReason    = "Superseded by an accepted change to this review. Previously sent input cannot be recalled."
	StageCanceledReason = "Stage canceled. Previously sent input cannot be recalled."
)

type stopKey struct{}
type stopRequest struct {
	stage, id, reason string
	through           int
}

// WithCancellation binds optional cancellation to the save that accepts the
// new inputs. A cutoff from the locked formal record excludes later attempts.
func WithCancellation(ctx context.Context, stage, id string, through int, reason string) context.Context {
	if through < 1 || reason == "" {
		return ctx
	}
	return context.WithValue(ctx, stopKey{}, stopRequest{stage: stage, id: id, through: through, reason: reason})
}

const cancelThroughSQL = `UPDATE native_neon_reviews SET state='canceled',reason=?
WHERE stage=? AND record_id=? AND attempt<=? AND state IN ('pending','running')`

// cancelThrough marks existing work in the formal transaction. If the optional
// journal fails, the returned function may run only after that transaction
// commits. Its attempt ceiling remains safe even after a subsequent admission.
func cancelThrough(ctx context.Context, tx *sql.Tx, stage, id string, through int, reason string) func(*sql.DB, string) {
	if through < 1 || !validStage(stage) || id == "" || reason == "" {
		return nil
	}
	if _, err := tx.ExecContext(ctx, "SAVEPOINT optional_neon_stop"); err == nil {
		_, writeErr := tx.ExecContext(ctx, cancelThroughSQL, reason, stage, id, through)
		if writeErr != nil {
			_, _ = tx.ExecContext(ctx, "ROLLBACK TO optional_neon_stop")
		}
		_, relErr := tx.ExecContext(ctx, "RELEASE optional_neon_stop")
		if writeErr == nil && relErr == nil {
			return nil
		}
	}
	return func(db *sql.DB, root string) {
		// Protect workers as soon as formal acceptance has committed, even if
		// the optional table remains readable but unwritable on every retry.
		markerCtx, release := context.WithTimeout(context.Background(), time.Second)
		markerErr := publishCutoff(markerCtx, root, stage, id, through, reason)
		release()
		retry, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		for i := 0; i < 2; i++ {
			if _, err := db.ExecContext(retry, cancelThroughSQL, reason, stage, id, through); err == nil {
				return
			}
			if i == 0 {
				select {
				case <-time.After(25 * time.Millisecond):
				case <-retry.Done():
				}
			}
		}
		if markerErr != nil {
			log.Printf("could not record advisory cancellation in either storage location for stage %s record %s through attempt %d: %v", stage, id, through, markerErr)
		}
	}
}

// CommitWithCancellation keeps the formal operation independent of advisory
// storage faults. A rollback never cancels work.
func (m *Manager) CommitWithCancellation(ctx context.Context, tx *sql.Tx, db *sql.DB) error {
	if m == nil {
		return tx.Commit()
	}
	var retry func(*sql.DB, string)
	if stop, ok := ctx.Value(stopKey{}).(stopRequest); ok {
		retry = cancelThrough(ctx, tx, stop.stage, stop.id, stop.through, stop.reason)
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if retry != nil {
		retry(db, m.root)
	}
	return nil
}

func cutoffPath(root, stage, id string) string {
	key := sha256.Sum256([]byte(stage + "\x00" + id))
	return filepath.Join(root, "paired-review", "cancellation-cutoffs", fmt.Sprintf("%x", key))
}

// Readers need no lock; replacement is atomic and independent of the worker
// owner. One bounded read covers a record even after many accepted attempts.
func readCutoff(path string) (int, string, error) {
	b, err := readPrivateMarker(path, 64)
	if os.IsNotExist(err) {
		return 0, "", nil
	}
	if err != nil {
		return 0, "", err
	}
	number, kind, ok := strings.Cut(string(b), " ")
	through, err := strconv.Atoi(number)
	if !ok || err != nil || through < 1 {
		return 0, "", errors.New("invalid advisory cancellation cutoff")
	}
	switch kind {
	case "superseded":
		return through, SupersededReason, nil
	case "canceled":
		return through, StageCanceledReason, nil
	}
	return 0, "", errors.New("invalid advisory cancellation reason")
}
func publishCutoff(ctx context.Context, root, stage, id string, through int, reason string) error {
	path := cutoffPath(root, stage, id)
	// Use a distinct record-scoped lock, even when the caller holds a formal stage lease.
	release, err := workspace.New(root).Acquire(ctx, path)
	if err != nil {
		return err
	}
	defer release()
	previous, _, err := readCutoff(path)
	if err != nil {
		return err
	}
	if previous >= through {
		return nil
	}
	kind := "superseded"
	if reason == StageCanceledReason {
		kind = "canceled"
	}
	return publishPrivateMarker(path, fmt.Sprintf("%d %s", through, kind), true)
}
func (m *Manager) supersededOutcome(t Ticket) (string, error) {
	through, reason, err := readCutoff(cutoffPath(m.root, t.Stage, t.RecordID))
	if err != nil || t.Attempt < 1 || t.Attempt > through {
		return "", err
	}
	return reason, nil
}
