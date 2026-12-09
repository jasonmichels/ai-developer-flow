package pairedreview

import (
	"context"
	"database/sql"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestCommittedCancellationStopsWorkWhenJournalRejectsEveryCancel(t *testing.T) {
	root, project, source := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "stage.db")
	db := openFixtureDB(t, path)
	peerDB := openFixtureDB(t, path)
	started, stopped := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	run := func(ctx context.Context, _, _, hash, _ string) (string, string, error) {
		calls.Add(1)
		switch hash {
		case "active":
			select {
			case <-started:
				t.Error("superseded running attempt was relaunched")
				return "", model, nil
			default:
			}
			close(started)
			<-ctx.Done()
			close(stopped)
		case "waiting":
			t.Error("superseded pending attempt reached the provider")
		}
		return hash + " report", model, nil
	}
	owner := fakeManager(t, root, db, run)
	peer := fakeManager(t, root, peerDB, run)
	const id = "replaced"
	reserve := func(m *Manager, d *sql.DB, attempt int, hash string, through int) *Ticket {
		t.Helper()
		ctx, tk := m.Accept(t.Context(), "requirements", id, project, hash, attempt)
		if tk == nil {
			t.Fatal("missing opt-in")
		}
		tk.SourceHash = source
		tx, err := d.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer tx.Rollback()
		Reserve(ctx, tx)
		if err = m.CommitWithCancellation(WithCancellation(ctx, "requirements", id, through, SupersededReason), tx, d); err != nil {
			t.Fatal("optional write blocked accepted transaction", err)
		}
		return tk
	}
	owner.Dispatch(reserve(owner, db, 1, "completed", 0), "q", root)
	owner.wg.Wait()
	active := reserve(owner, db, 2, "active", 0)
	owner.Dispatch(active, "q", root)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("provider never started")
	}
	waiting := reserve(owner, db, 3, "waiting", 0)
	if _, err := db.Exec("CREATE TRIGGER reject_cancel BEFORE UPDATE OF state ON native_neon_reviews WHEN NEW.state='canceled' BEGIN SELECT RAISE(FAIL,'persistently unwritable'); END"); err != nil {
		t.Fatal(err)
	}
	replacement := reserve(peer, peerDB, 4, "replacement", 3)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not observe cancellation from peer")
	}
	owner.wg.Wait()
	owner.Dispatch(active, "replay", root)
	owner.Dispatch(waiting, "delayed dispatch", root)
	owner.wg.Wait()
	for i, want := range []string{"completed", "canceled", "canceled", "pending"} {
		s, err := peer.Status(t.Context(), "requirements", id, i+1)
		if err != nil || s.Status != want || (want == "canceled" && (s.Reason != SupersededReason || s.Report != "")) || (want == "completed" && s.Report != "completed report") {
			t.Fatalf("attempt %d got %+v, %v; want %s", i+1, s, err, want)
		}
	}
	peer.Dispatch(replacement, "q", root)
	peer.wg.Wait()
	if s, err := peer.Status(t.Context(), "requirements", id, 4); err != nil || s.Status != "completed" || s.Report != "replacement report" || calls.Load() != 3 {
		t.Fatal(s, err, calls.Load())
	}
}
