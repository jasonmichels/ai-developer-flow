package pairedreview

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestCancellationBoundAndTransactionOutcome(t *testing.T) {
	db := openFixtureDB(t, filepath.Join(t.TempDir(), "cancellations.db"))
	if _, err := db.Exec(journal); err != nil {
		t.Fatal(err)
	}
	type row struct {
		stage, id string
		number    int
		state     string
	}
	rows := []row{{"planning", "p", 1, "completed"}, {"planning", "p", 2, "running"}, {"planning", "p", 3, "pending"}, {"planning", "p", 4, "pending"}, {"planning", "q", 1, "running"}, {"implementation", "p", 1, "running"}}
	for _, r := range rows {
		if _, err := db.Exec("INSERT INTO native_neon_reviews(stage,record_id,attempt,state,input_hash,source_hash,project,generation,owner) VALUES (?,?,?,?, 'h','s','p','g','o')", r.stage, r.id, r.number, r.state); err != nil {
			t.Fatal(err)
		}
	}
	check := func(changed bool) {
		t.Helper()
		for _, r := range rows {
			var state, reason string
			if err := db.QueryRow("SELECT state,reason FROM native_neon_reviews WHERE stage=? AND record_id=? AND attempt=?", r.stage, r.id, r.number).Scan(&state, &reason); err != nil {
				t.Fatal(err)
			}
			want := r.state
			if changed && r.stage == "planning" && r.id == "p" && (r.number == 2 || r.number == 3) {
				want = "canceled"
				if reason != SupersededReason {
					t.Fatal("missing reason", reason)
				}
			}
			if state != want {
				t.Fatalf("%+v: got %s, want %s", r, state, want)
			}
		}
	}
	ctx := context.Background()
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if retry := cancelThrough(ctx, tx, "planning", "p", 3, SupersededReason); retry != nil {
		t.Fatal("unexpected cancellation failure")
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	check(false)
	// Fail the optional write, then make it available again between the formal commit and recovery.
	if _, err = db.Exec("CREATE TRIGGER fail_stop BEFORE UPDATE ON native_neon_reviews BEGIN SELECT RAISE(FAIL,'offline'); END"); err != nil {
		t.Fatal(err)
	}
	tx, err = db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	retry := cancelThrough(ctx, tx, "planning", "p", 3, SupersededReason)
	if retry == nil {
		t.Fatal("missing bounded recovery")
	}
	if err = tx.Commit(); err != nil {
		t.Fatalf("optional journal prevented formal commit: %v", err)
	}
	check(false)
	if _, err = db.Exec("DROP TRIGGER fail_stop"); err != nil {
		t.Fatal(err)
	}
	retry(db, t.TempDir())
	check(true)
}

func TestSupersededWorkerStopsAcrossManagers(t *testing.T) {
	root, project, source := sourceFixture(t)
	path := filepath.Join(root, "stage.db")
	db := openFixtureDB(t, path)
	started, stopped := make(chan struct{}), make(chan struct{})
	first := fakeManager(t, root, db, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
		close(started)
		<-ctx.Done()
		close(stopped)
		return "obsolete", model, nil
	})
	otherDB := openFixtureDB(t, path)
	second := fakeManager(t, root, otherDB, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("duplicate provider launch")
		return "", model, nil
	})
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	first.Dispatch(accept(t, first, db, project, source, "old", false), "question", root)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("worker did not start")
	}
	ctx, tk := second.Accept(context.Background(), "requirements", "old", project, "new-input", 2)
	tx, err := otherDB.BeginTx(ctx, nil)
	if err != nil || tk == nil {
		t.Fatal(tk, err)
	}
	defer tx.Rollback()
	Reserve(ctx, tx)
	if err = second.CommitWithCancellation(WithCancellation(ctx, "requirements", "old", 1, SupersededReason), tx, otherDB); err != nil {
		t.Fatal(err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("superseded worker kept running")
	}
	first.wg.Wait()
	for i, want := range []string{"canceled", "pending"} {
		s, err := second.Status(ctx, "requirements", "old", i+1)
		if err != nil || s.Status != want || s.Report != "" {
			t.Fatalf("attempt %d status %+v, err %v", i+1, s, err)
		}
	}
}

// Writers on separate services can reach the fallback out of order. The
// published upper bound must never move backward or cross stages and records.
func TestCutoffPublicationIsPrivateAndMonotonic(t *testing.T) {
	root := t.TempDir()
	m := &Manager{root: root}
	errs := make(chan error, 5)
	for _, n := range []int{2, 5, 1, 4, 3} {
		go func() {
			reason := SupersededReason
			if n == 5 {
				reason = StageCanceledReason
			}
			errs <- publishCutoff(t.Context(), root, "implementation", "record", n, reason)
		}()
	}
	for range 5 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if err := publishCutoff(t.Context(), root, "implementation", "record", 2, SupersededReason); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		stage, id string
		n         int
		want      string
	}{
		{"implementation", "record", 2, StageCanceledReason}, {"implementation", "record", 5, StageCanceledReason}, {"implementation", "record", 6, ""}, {"planning", "record", 2, ""}, {"implementation", "other", 1, ""},
	} {
		reason, err := m.supersededOutcome(Ticket{Stage: tc.stage, RecordID: tc.id, Attempt: tc.n})
		if err != nil || reason != tc.want {
			t.Fatalf("%+v got %q, %v", tc, reason, err)
		}
	}
	st, err := os.Stat(cutoffPath(root, "implementation", "record"))
	if err != nil || st.Mode().Perm() != 0600 || st.Size() > 64 {
		t.Fatal(st, err)
	}
}

func TestFailedFormalCommitPublishesNoCutoff(t *testing.T) {
	root := t.TempDir()
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	if _, err := db.Exec(journal); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`PRAGMA foreign_keys=ON;
 CREATE TABLE parent(id INTEGER PRIMARY KEY);
 CREATE TABLE formal(parent_id INTEGER REFERENCES parent(id) DEFERRABLE INITIALLY DEFERRED);
 INSERT INTO native_neon_reviews(stage,record_id,attempt,state,input_hash,source_hash,project,generation,owner)
 VALUES ('planning','p',1,'pending','h','s','p','g','o');
 CREATE TRIGGER block_stop BEFORE UPDATE ON native_neon_reviews BEGIN SELECT RAISE(FAIL,'offline'); END`); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec("INSERT INTO formal VALUES(42)"); err != nil {
		t.Fatal(err)
	}
	ctx := WithCancellation(t.Context(), "planning", "p", 1, SupersededReason)
	if err = (&Manager{root: root}).CommitWithCancellation(ctx, tx, db); err == nil {
		t.Fatal("formal commit should have failed")
	}
	if _, err = os.Stat(cutoffPath(root, "planning", "p")); !os.IsNotExist(err) {
		t.Fatal("rolled back acceptance published a cutoff", err)
	}
}
