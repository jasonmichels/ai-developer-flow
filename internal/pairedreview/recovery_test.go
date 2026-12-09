package pairedreview

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// RAISE(FAIL) leaves the counter increment visible but prevents the row
// transition. This makes transient faults deterministic without sleeping for a retry.
func injectWriteFault(t *testing.T, db *sql.DB, state string, count int) {
	t.Helper()
	_, err := db.Exec(fmt.Sprintf(`CREATE TABLE fault_count(hits INTEGER NOT NULL);
INSERT INTO fault_count VALUES(0);
CREATE TRIGGER inject_fault BEFORE UPDATE OF state ON native_neon_reviews WHEN NEW.state='%s' BEGIN
 UPDATE fault_count SET hits=hits+1;
 SELECT CASE WHEN (SELECT hits FROM fault_count)<=%d THEN RAISE(FAIL,'injected write failure') END;
END;`, state, count))
	if err != nil {
		t.Fatal(err)
	}
}

func TestRetryWorkerStateWritesWithoutRepeatingProvider(t *testing.T) {
	for _, phase := range []string{"running", "completed"} {
		for _, persistent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/persistent=%t", phase, persistent), func(t *testing.T) {
				root, project, source := sourceFixture(t)
				if _, err := Configure(root, project, "enable"); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, "stage.db")
				db := openFixtureDB(t, path)
				var calls atomic.Int32
				m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
					calls.Add(1)
					return "private finding", model, nil
				})
				peer := fakeManager(t, root, openFixtureDB(t, path), func(context.Context, string, string, string, string) (string, string, error) {
					t.Error("peer launched provider")
					return "", "", nil
				})
				tk := accept(t, m, db, project, source, "fault", false)
				failCount := 2
				if persistent {
					failCount = 100
				}
				injectWriteFault(t, db, phase, failCount)
				m.Dispatch(tk, "prompt", root)
				dup := *tk
				m.Dispatch(&dup, "duplicate prompt", root)
				m.wg.Wait()
				wantHits, wantCalls := 3, int32(1)
				if persistent {
					wantHits = 4
					if phase == "running" {
						wantCalls = 0
					}
				}
				var hits int
				if err := db.QueryRow("SELECT hits FROM fault_count").Scan(&hits); err != nil || hits != wantHits || calls.Load() != wantCalls {
					t.Fatalf("attempts=%d calls=%d err=%v; wanted %d writes, %d calls", hits, calls.Load(), err, wantHits, wantCalls)
				}
				if persistent {
					// Even after the initial failure clears, a replay must not
					// use a stranded pending row to launch late.
					if _, err := db.Exec("DROP TRIGGER inject_fault"); err != nil {
						t.Fatal(err)
					}
					m.Dispatch(&dup, "delayed duplicate", root)
					m.wg.Wait()
					if calls.Load() != wantCalls {
						t.Fatal("provider relaunched")
					}
					st, err := os.Stat(m.outcomePath(recoveryKey(*tk)))
					if err != nil || st.Mode().Perm() != 0600 || st.Size() > 32 {
						t.Fatalf("invalid marker: %v, %v", st, err)
					}
					// The peer must see a truthful state while the owner is alive
					// even when a repair write also fails.
					if _, err = db.Exec("CREATE TRIGGER block_repair BEFORE UPDATE OF state ON native_neon_reviews WHEN NEW.state='unavailable' BEGIN SELECT RAISE(FAIL,'unwritable'); END"); err != nil {
						t.Fatal(err)
					}
					s := waitStatus(t, peer, "fault", "unavailable")
					if s.Report != "" || s.InputHash != tk.InputHash || s.Attempt != tk.Attempt {
						t.Fatal(s)
					}
					if _, err = db.Exec("DROP TRIGGER block_repair"); err != nil {
						t.Fatal(err)
					}
					waitStatus(t, m, "fault", "unavailable")
					waitStatus(t, peer, "fault", "unavailable")
					var state string
					if err := db.QueryRow("SELECT state FROM native_neon_reviews WHERE record_id='fault'").Scan(&state); err != nil || state != "unavailable" {
						t.Fatal(state, err)
					}
				} else {
					s := waitStatus(t, peer, "fault", "completed")
					if s.Report != "private finding" {
						t.Fatal(s)
					}
					if _, err := os.Stat(m.outcomePath(recoveryKey(*tk))); !os.IsNotExist(err) {
						t.Fatal("successful retry left a failure marker", err)
					}
				}
			})
		}
	}
}

func TestWriteFailureVisibleInSeparateProcessWhileOwnerLives(t *testing.T) {
	const rootVar = "NEON_WRITE_FAILURE_TEST_ROOT"
	if root := os.Getenv(rootVar); root != "" {
		db := openFixtureDB(t, filepath.Join(root, "stage.db"))
		peer := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
			t.Error("status lookup launched provider")
			return "", "", nil
		})
		for id, want := range map[string]string{"worker-exited": "unavailable", "awaiting-dispatch": "pending"} {
			s, err := peer.Status(t.Context(), "requirements", id, 1)
			if err != nil || s.Status != want || s.InputHash != "input-digest" || s.Report != "" {
				t.Fatalf("child lookup for %s: %+v, %v", id, s, err)
			}
		}
		return
	}
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	var calls atomic.Int32
	owner := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		calls.Add(1)
		return "uncommitted report", model, nil
	})
	accept(t, owner, db, project, hash, "awaiting-dispatch", false)
	tk := accept(t, owner, db, project, hash, "worker-exited", false)
	injectWriteFault(t, db, "completed", 100)
	owner.Dispatch(tk, "prompt", root)
	owner.wg.Wait()
	// Make the subprocess the first observer. The original row is still
	// running, and the live owner holds its lock throughout the test.
	var raw string
	if err := db.QueryRow("SELECT state FROM native_neon_reviews WHERE record_id='worker-exited'").Scan(&raw); err != nil || raw != "running" || calls.Load() != 1 {
		t.Fatal(raw, calls.Load(), err)
	}
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-test.run=^TestWriteFailureVisibleInSeparateProcessWhileOwnerLives$")
	cmd.Env = append(os.Environ(), rootVar+"="+root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("subprocess: %v\n%s", err, out)
	}
	if err := db.QueryRow("SELECT state FROM native_neon_reviews WHERE record_id='worker-exited'").Scan(&raw); err != nil || raw != "unavailable" {
		t.Fatal("subprocess failed to reconcile worker outcome", raw, err)
	}
}

func TestCancelWinsDuringTerminalWriteRetry(t *testing.T) {
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "stage.db")
	db := openFixtureDB(t, path)
	var calls atomic.Int32
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		calls.Add(1)
		return "discard this", model, nil
	})
	peer := fakeManager(t, root, openFixtureDB(t, path), m.run)
	tk := accept(t, m, db, project, hash, "cancel", false)
	injectWriteFault(t, db, "completed", 100)
	m.Dispatch(tk, "prompt", root)
	ctx, stop := context.WithTimeout(t.Context(), 5*time.Second)
	defer stop()
	for {
		var count int
		if err := db.QueryRowContext(ctx, "SELECT hits FROM fault_count").Scan(&count); err != nil {
			t.Fatal(err)
		}
		if count != 0 {
			break
		}
		time.Sleep(time.Millisecond)
	}
	peer.Cancel("requirements", "cancel")
	m.wg.Wait()
	m.Dispatch(tk, "duplicate", root)
	m.wg.Wait()
	s := waitStatus(t, m, "cancel", "canceled")
	if calls.Load() != 1 || s.Report != "" {
		t.Fatal(calls.Load(), s)
	}
}

func TestFailedPreflightWritePreservesStopCause(t *testing.T) {
	for _, state := range []string{"canceled", "interrupted"} {
		t.Run(state, func(t *testing.T) {
			root, project, hash := sourceFixture(t)
			if _, err := Configure(root, project, "enable"); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(root, "stage.db")
			db := openFixtureDB(t, path)
			m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
				t.Error("stopped attempt launched")
				return "", "", nil
			})
			peer := fakeManager(t, root, openFixtureDB(t, path), m.run)
			tk := accept(t, m, db, project, hash, "stopped", false)
			injectWriteFault(t, db, state, 100)
			m.endPending(tk, state, "preflight stopped")
			m.Dispatch(tk, "duplicate", root)
			m.wg.Wait()
			s := waitStatus(t, peer, "stopped", state)
			if s.Report != "" {
				t.Fatal(s)
			}
		})
	}
}

func TestRetryWriteHonorsCanceledContext(t *testing.T) {
	ctx, stop := context.WithCancel(t.Context())
	var writes int
	_, err := retryWrite(ctx, func(context.Context) (sql.Result, error) { writes++; stop(); return nil, errors.New("unavailable") })
	if !errors.Is(err, context.Canceled) || writes != 1 {
		t.Fatalf("writes=%d err=%v", writes, err)
	}
}

func TestWorkerFinalizesSupersededPendingRow(t *testing.T) {
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("superseded pending row launched provider")
		return "", model, nil
	})
	tk := accept(t, m, db, project, hash, "superseded-pending", false)
	if err := publishCutoff(t.Context(), root, "requirements", tk.RecordID, tk.Attempt, SupersededReason); err != nil {
		t.Fatal(err)
	}
	m.Dispatch(tk, "prompt", root)
	m.wg.Wait()
	var state, reason string
	if err := db.QueryRow("SELECT state,reason FROM native_neon_reviews WHERE record_id=?", tk.RecordID).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "canceled" || reason != SupersededReason {
		t.Fatalf("worker left superseded pending row as state=%q reason=%q", state, reason)
	}
}

func TestClosePreservesRecordedStopOutcomes(t *testing.T) {
	t.Run("write failure markers survive Close before Status", func(t *testing.T) {
		for _, phase := range []string{"running", "completed"} {
			t.Run(phase, func(t *testing.T) {
				root, project, hash := sourceFixture(t)
				if _, err := Configure(root, project, "enable"); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(root, "stage.db")
				db := openFixtureDB(t, path)
				m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
					return "finding", model, nil
				})
				tk := accept(t, m, db, project, hash, "wf-"+phase, false)
				injectWriteFault(t, db, phase, 100)
				m.Dispatch(tk, "prompt", root)
				m.wg.Wait()
				// Transient DB fault clears before Close, and no Status call has occurred yet.
				if _, err := db.Exec("DROP TRIGGER inject_fault"); err != nil {
					t.Fatal(err)
				}
				m.Close()
				var state string
				if err := db.QueryRow("SELECT state FROM native_neon_reviews WHERE record_id=?", tk.RecordID).Scan(&state); err != nil {
					t.Fatal(err)
				}
				if state != "unavailable" {
					t.Fatalf("Close overwrote %s write-failure row as %q, want unavailable", phase, state)
				}
				peer := fakeManager(t, root, openFixtureDB(t, path), func(context.Context, string, string, string, string) (string, string, error) {
					t.Error("status lookup launched provider")
					return "", "", nil
				})
				got, err := peer.Status(t.Context(), "requirements", tk.RecordID, 1)
				if err != nil || got.Status != "unavailable" || got.Report != "" {
					t.Fatalf("peer saw %+v, %v; want unavailable", got, err)
				}
			})
		}
	})

	t.Run("superseded cutoff, opt-in change, corrupt cutoff, and ordinary pending on Close", func(t *testing.T) {
		root, project, hash := sourceFixture(t)
		if _, err := Configure(root, project, "enable"); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "stage.db")
		db := openFixtureDB(t, path)
		m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
			t.Error("unexpected provider launch")
			return "", model, nil
		})
		superseded := accept(t, m, db, project, hash, "cutoff-pending", false)
		corrupt := accept(t, m, db, project, hash, "corrupt-cutoff", false)
		ordinary := accept(t, m, db, project, hash, "ordinary-pending", false)

		if err := publishCutoff(t.Context(), root, "requirements", superseded.RecordID, superseded.Attempt, SupersededReason); err != nil {
			t.Fatal(err)
		}
		if err := publishPrivateMarker(cutoffPath(root, "requirements", corrupt.RecordID), "bad-cutoff", true); err != nil {
			t.Fatal(err)
		}
		m.Close()

		peer := fakeManager(t, root, openFixtureDB(t, path), func(context.Context, string, string, string, string) (string, string, error) {
			t.Error("status lookup launched provider")
			return "", "", nil
		})
		for _, tc := range []struct {
			id, wantDB, wantStatus, wantReason string
		}{
			{superseded.RecordID, "canceled", "canceled", SupersededReason},
			{corrupt.RecordID, "pending", "unavailable", "Cannot verify whether this advisory was canceled."},
			{ordinary.RecordID, "interrupted", "interrupted", "Owning process stopped before completion; no automatic retry."},
		} {
			var dbState string
			if err := db.QueryRow("SELECT state FROM native_neon_reviews WHERE record_id=?", tc.id).Scan(&dbState); err != nil {
				t.Fatal(err)
			}
			if dbState != tc.wantDB {
				t.Fatalf("%s: db state=%q, want %q", tc.id, dbState, tc.wantDB)
			}
			got, err := peer.Status(t.Context(), "requirements", tc.id, 1)
			if err != nil || got.Status != tc.wantStatus || got.Reason != tc.wantReason || got.Report != "" {
				t.Fatalf("%s: status=%+v err=%v, want %q/%q", tc.id, got, err, tc.wantStatus, tc.wantReason)
			}
		}
	})

	t.Run("disabled project opt-in preserved as canceled on Close", func(t *testing.T) {
		root, project, hash := sourceFixture(t)
		if _, err := Configure(root, project, "enable"); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(root, "stage.db")
		db := openFixtureDB(t, path)
		m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
			t.Error("unexpected provider launch")
			return "", model, nil
		})
		tk := accept(t, m, db, project, hash, "opt-out-pending", false)
		if _, err := Configure(root, project, "disable"); err != nil {
			t.Fatal(err)
		}
		m.Close()
		var dbState, dbReason string
		if err := db.QueryRow("SELECT state,reason FROM native_neon_reviews WHERE record_id=?", tk.RecordID).Scan(&dbState, &dbReason); err != nil {
			t.Fatal(err)
		}
		if dbState != "canceled" || dbReason != "The project opt-in changed." {
			t.Fatalf("got state=%q reason=%q, want canceled/opt-in changed", dbState, dbReason)
		}
	})
}
