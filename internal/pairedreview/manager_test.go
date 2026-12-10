package pairedreview

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"developeragent/internal/runner"
	"developeragent/internal/workspace"
	_ "modernc.org/sqlite"
)

func openFixtureDB(t *testing.T, path string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", path+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	return db
}
func fakeManager(t *testing.T, root string, db *sql.DB, run func(context.Context, string, string, string, string) (string, string, error)) *Manager {
	t.Helper()
	m, err := Open(root, run)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err = m.Register("requirements", db); err != nil {
		t.Fatal(err)
	}
	return m
}
func sourceFixture(t *testing.T) (root, project, hash string) {
	t.Helper()
	dir := t.TempDir()
	root = filepath.Join(dir, "data")
	project = filepath.Join(dir, "project")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "ticket.txt"), []byte("review fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	snap, err := workspace.New(root).RequirementsSnapshot(context.Background(), project)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.RemoveSnapshot(snap.Path)
	return root, project, snap.Hash
}
func accept(t *testing.T, m *Manager, db *sql.DB, project, source, id string, rollback bool) *Ticket {
	t.Helper()
	ctx, ticket := m.Accept(context.Background(), "requirements", id, project, "input-digest", 1)
	if ticket == nil {
		t.Fatal("missing opt-in")
	}
	ticket.SourceHash = source
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	Reserve(ctx, tx)
	if !rollback {
		if err = tx.Commit(); err != nil {
			t.Fatal(err)
		}
	}
	return ticket
}
func waitStatus(t *testing.T, m *Manager, id string, terminal ...string) Status {
	t.Helper()
	until := time.Now().Add(8 * time.Second)
	for {
		s, err := m.Status(context.Background(), "requirements", id, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, state := range terminal {
			if state == s.Status {
				return s
			}
		}
		if time.Now().After(until) {
			t.Fatalf("timed out; last status %s", s.Status)
		}
		time.Sleep(10 * time.Millisecond)
	}
}
func TestPairedProjectConsent(t *testing.T) {
	root, project, _ := sourceFixture(t)
	if ok, e := Configure(root, project, "status"); ok || e != nil {
		t.Fatal(ok, e)
	}
	alias := filepath.Join(filepath.Dir(project), "alias")
	if e := os.Symlink(project, alias); e != nil {
		t.Fatal(e)
	}
	if ok, e := Configure(root, alias, "enable"); !ok || e != nil {
		t.Fatal(ok, e)
	}
	g, _ := generation(root, project)
	if ok, e := Configure(root, project, "enable"); !ok || e != nil {
		t.Fatal(ok, e)
	}
	same, _ := generation(root, project)
	if same != g {
		t.Fatal("redundant enable invalidated active jobs")
	}
	if other, e := Configure(root, filepath.Dir(project), "status"); other || e != nil {
		t.Fatal("consent escaped canonical root", e)
	}
	if ok, e := Configure(root, alias, "disable"); ok || e != nil {
		t.Fatal(ok, e)
	}
	if _, e := Configure(root, project, "enable"); e != nil {
		t.Fatal(e)
	}
	got, _ := generation(root, project)
	if got == g || got == "" {
		t.Fatal("disable/re-enable reused stale grant")
	}
}
func TestNeonIndependentLifecycle(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		run        func(context.Context, string, string, string, string) (string, string, error)
	}{
		{"success", "completed", func(_ context.Context, p, q, h, evidenceDir string) (string, string, error) {
			if evidenceDir != filepath.Join(filepath.Dir(p), "data") || !filepath.IsAbs(p) || !strings.Contains(q, "original task") || h != "input-digest" {
				return "", "", errors.New("input mismatch")
			}
			return "one finding", model, nil
		}},
		{"missing", "skipped", func(context.Context, string, string, string, string) (string, string, error) {
			return "", "", runner.ErrNeonMissing
		}},
		{"failed", "failed", func(context.Context, string, string, string, string) (string, string, error) {
			return "", "", errors.New("quota exhausted")
		}},
		{"wrong-model", "failed", func(context.Context, string, string, string, string) (string, string, error) {
			return "bad", "medium", nil
		}},
		{"mutation", "source_changed", func(_ context.Context, project, _, _, _ string) (string, string, error) {
			return "changed", model, os.WriteFile(filepath.Join(project, "ticket.txt"), []byte("changed"), 0600)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, project, hash := sourceFixture(t)
			db := openFixtureDB(t, filepath.Join(root, "stage.db"))
			m := fakeManager(t, root, db, tc.run)
			if _, ticket := m.Accept(context.Background(), "requirements", "absent", project, "digest", 1); ticket != nil {
				t.Fatal("disabled project scheduled")
			}
			if _, e := Configure(root, project, "enable"); e != nil {
				t.Fatal(e)
			}
			ticket := accept(t, m, db, project, hash, "abc", false)
			s, e := m.Status(context.Background(), "requirements", "abc", 1)
			if e != nil || s.Status != "pending" {
				t.Fatal(s, e)
			}
			m.Dispatch(ticket, "original task", root)
			s = waitStatus(t, m, "abc", tc.want)
			if s.InputHash != "input-digest" || s.Attempt != 1 || s.PromptHash == "" || s.RequestedModel != model {
				t.Fatal(s)
			}
			if (s.Report != "") != (tc.want == "completed") {
				t.Fatal("unexpected visible output", s)
			}
		})
	}
}
func TestOptedInClaudeWithoutNeonOwnerLock(t *testing.T) {
	root, project, _ := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	// An existing non-directory at the lock directory reliably fails even as root.
	if err := os.WriteFile(filepath.Join(root, "paired-review", "locks"), []byte("unavailable"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := Open(root, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("Neon launched without the owner lock")
		return "", model, nil
	})
	if err == nil || m == nil {
		t.Fatal("expected a degraded manager and a diagnostic", err)
	}
	defer m.Close()
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	if err := m.Register("requirements", db); err != nil {
		t.Fatal(err)
	}
	// Pre-create an otherwise writable journal to prove degradation prevents reservation.
	if _, err := db.Exec(journal); err != nil {
		t.Fatal(err)
	}
	ctx, tk := m.Accept(context.Background(), "requirements", "opt-in", project, "input", 1)
	if tk == nil || !m.Enabled(project) {
		t.Fatal("lost normal Claude permissions despite project opt-in")
	}
	tx, err := db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	Reserve(ctx, tx)
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	m.Dispatch(tk, "question", root)
	m.Fail(tk, "unexpected")
	m.wg.Wait()
	var rows int
	if err := db.QueryRow("SELECT count(*) FROM native_neon_reviews").Scan(&rows); err != nil || rows != 0 {
		t.Fatal(rows, err)
	}
	got, err := m.Status(ctx, "requirements", "opt-in", 1)
	if err != nil || got.Status != "unavailable" {
		t.Fatal(got, err)
	}
	if _, err := Configure(root, project, "disable"); err != nil {
		t.Fatal(err)
	}
	if _, tk := m.Accept(ctx, "requirements", "disabled", project, "input", 1); tk != nil {
		t.Fatal("enabled normal mode for a disabled project")
	}
	m.Close()
}

func TestFrozenEvidenceVerifiedAroundNeon(t *testing.T) {
	for _, after := range []bool{false, true} {
		root, project, hash := sourceFixture(t)
		db := openFixtureDB(t, filepath.Join(root, "stage.db"))
		changed := !after
		launched := 0
		m := fakeManager(t, root, db, func(_ context.Context, _, _, _, _ string) (string, string, error) {
			launched++
			changed = true
			return "unverified recommendation", model, nil
		})
		if _, e := Configure(root, project, "enable"); e != nil {
			t.Fatal(e)
		}
		tk := accept(t, m, db, project, hash, "freeze", false)
		tk.VerifyEvidence = func(context.Context) error {
			if changed {
				return errors.New("evidence changed")
			}
			return nil
		}
		m.Dispatch(tk, "stage question", root)
		m.wg.Wait()
		s := waitStatus(t, m, "freeze", "unverifiable")
		if s.Report != "" || (launched == 1) != after {
			t.Fatal(launched, s)
		}
	}
}

func TestStopWhileVerifyingEvidence(t *testing.T) {
	root, project, hash := sourceFixture(t)
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("launched after server stop")
		return "", model, nil
	})
	if _, e := Configure(root, project, "enable"); e != nil {
		t.Fatal(e)
	}
	tk := accept(t, m, db, project, hash, "stop", false)
	entered := make(chan struct{})
	tk.VerifyEvidence = func(ctx context.Context) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	}
	m.Dispatch(tk, "question", root)
	select {
	case <-entered:
	case <-time.After(5 * time.Second):
		t.Fatal("preflight did not start")
	}
	m.Close()
	waitStatus(t, m, "stop", "interrupted")
}

func TestNoLaunchWithoutCommittedReservation(t *testing.T) {
	root, project, hash := sourceFixture(t)
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	called := make(chan bool, 1)
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		called <- true
		return "report", model, nil
	})
	if _, e := Configure(root, project, "enable"); e != nil {
		t.Fatal(e)
	}
	ticket := accept(t, m, db, project, hash, "miss", true)
	m.Dispatch(ticket, "q", "e")
	m.wg.Wait()
	s, e := m.Status(context.Background(), "requirements", "miss", 0)
	if e != nil || s.Status != "no_record" {
		t.Fatal(s, e)
	}
	if _, e = db.Exec("DROP TABLE native_neon_reviews"); e != nil {
		t.Fatal(e)
	}
	ctx, ticket := m.Accept(context.Background(), "requirements", "fault", project, "hash", 1)
	tx, e := db.BeginTx(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = tx.Exec("CREATE TABLE formal_stage(id INTEGER)"); e != nil {
		t.Fatal(e)
	}
	Reserve(ctx, tx)
	if _, e = tx.Exec("INSERT INTO formal_stage VALUES(1)"); e != nil {
		t.Fatal(e)
	}
	if e = tx.Commit(); e != nil {
		t.Fatal(e)
	}
	m.Dispatch(ticket, "q", "e")
	m.wg.Wait()
	select {
	case <-called:
		t.Fatal("launched unjournaled job")
	default:
	}
	var n int
	if e = db.QueryRow("SELECT COUNT(*) FROM formal_stage").Scan(&n); e != nil || n != 1 {
		t.Fatal(n, e)
	}
}
func TestCancelAcrossManagers(t *testing.T) {
	for _, method := range []string{"cancel", "disable"} {
		t.Run(method, func(t *testing.T) {
			root, project, hash := sourceFixture(t)
			db := openFixtureDB(t, filepath.Join(root, "stage.db"))
			started := make(chan struct{})
			returned := make(chan struct{})
			run := func(ctx context.Context, _, _, _, _ string) (string, string, error) {
				close(started)
				<-ctx.Done()
				close(returned)
				return "", "", ctx.Err()
			}
			m := fakeManager(t, root, db, run)
			other := fakeManager(t, root, db, run)
			if _, e := Configure(root, project, "enable"); e != nil {
				t.Fatal(e)
			}
			tk := accept(t, m, db, project, hash, "cancel", false)
			m.Dispatch(tk, "question", "evidence")
			select {
			case <-started:
			case <-time.After(5 * time.Second):
				t.Fatal("not started")
			}
			if method == "cancel" {
				other.Cancel("requirements", "cancel")
			} else {
				if _, e := Configure(root, project, "disable"); e != nil {
					t.Fatal(e)
				}
			}
			select {
			case <-returned:
			case <-time.After(5 * time.Second):
				t.Fatal("not canceled")
			}
			waitStatus(t, other, "cancel", "canceled")
		})
	}
}
func TestOrphanHasNoRetry(t *testing.T) {
	root, project, hash := sourceFixture(t)
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("orphan restarted")
		return "", model, nil
	})
	if _, e := Configure(root, project, "enable"); e != nil {
		t.Fatal(e)
	}
	tk := accept(t, m, db, project, hash, "lost", false)
	if _, e := db.Exec("UPDATE native_neon_reviews SET owner='absent-owner' WHERE record_id='lost'"); e != nil {
		t.Fatal(e)
	}
	waitStatus(t, m, "lost", "interrupted")
	m.Dispatch(tk, "q", "p")
	m.wg.Wait()
	waitStatus(t, m, "lost", "interrupted")
}
func TestDuplicateAcrossProcesses(t *testing.T) {
	if root := os.Getenv("PAIREDREVIEW_FIXTURE_ROOT"); root != "" {
		db := openFixtureDB(t, filepath.Join(root, "stage.db"))
		m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
			f, e := os.OpenFile(filepath.Join(root, "launches"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if e != nil {
				return "", "", e
			}
			defer f.Close()
			_, e = f.WriteString("one\n")
			return "ok", model, e
		})
		tk := accept(t, m, db, os.Getenv("PAIREDREVIEW_FIXTURE_PROJECT"), os.Getenv("PAIREDREVIEW_FIXTURE_HASH"), "duplicate", false)
		m.Dispatch(tk, "q", "e")
		m.Dispatch(tk, "q", "e")
		waitStatus(t, m, "duplicate", "completed")
		return
	}
	root, project, hash := sourceFixture(t)
	if _, e := Configure(root, project, "enable"); e != nil {
		t.Fatal(e)
	}
	bin, e := os.Executable()
	if e != nil {
		t.Fatal(e)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	var cmds []*exec.Cmd
	var logs []*bytes.Buffer
	for range 2 {
		cmd := exec.CommandContext(ctx, bin, "-test.run=^TestDuplicateAcrossProcesses$")
		cmd.Env = append(os.Environ(), "PAIREDREVIEW_FIXTURE_ROOT="+root, "PAIREDREVIEW_FIXTURE_PROJECT="+project, "PAIREDREVIEW_FIXTURE_HASH="+hash)
		buf := new(bytes.Buffer)
		cmd.Stdout = buf
		cmd.Stderr = buf
		if e := cmd.Start(); e != nil {
			t.Fatal(e)
		}
		cmds = append(cmds, cmd)
		logs = append(logs, buf)
	}
	for i, cmd := range cmds {
		if e := cmd.Wait(); e != nil {
			t.Fatalf("%v: %s", e, logs[i].String())
		}
	}
	b, e := os.ReadFile(filepath.Join(root, "launches"))
	if e != nil || string(b) != "one\n" {
		t.Fatalf("unexpected launches %q: %v", b, e)
	}
}

func TestProcessExitWithPendingAndRunningAdvisories(t *testing.T) {
	if root := os.Getenv("NEON_CRASH_TEST_ROOT"); root != "" {
		project := os.Getenv("NEON_CRASH_TEST_PROJECT")
		hash := os.Getenv("NEON_CRASH_TEST_HASH")
		db := openFixtureDB(t, filepath.Join(root, "crash.db"))
		started := make(chan struct{})
		m := fakeManager(t, root, db, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
			close(started)
			<-ctx.Done()
			return "", model, ctx.Err()
		})
		accept(t, m, db, project, hash, "pending-at-exit", false)
		m.Dispatch(accept(t, m, db, project, hash, "running-at-exit", false), "q", root)
		<-started
		if err := os.WriteFile(filepath.Join(root, "ready"), nil, 0600); err != nil {
			t.Fatal(err)
		}
		select {}
	}
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "crash.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("lookup launched Neon")
		return "", "", nil
	})
	bin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "-test.run=^TestProcessExitWithPendingAndRunningAdvisories$")
	cmd.Env = append(os.Environ(), "NEON_CRASH_TEST_ROOT="+root, "NEON_CRASH_TEST_PROJECT="+project, "NEON_CRASH_TEST_HASH="+hash)
	var logs bytes.Buffer
	cmd.Stdout, cmd.Stderr = &logs, &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = cmd.Process.Kill()
			_ = cmd.Wait()
		}
	}()
	for {
		if _, err := os.Stat(filepath.Join(root, "ready")); err == nil {
			break
		}
		if ctx.Err() != nil {
			t.Fatal("child never reached reservation and launch", ctx.Err())
		}
		time.Sleep(10 * time.Millisecond)
	}
	waitStatus(t, m, "pending-at-exit", "pending")
	waitStatus(t, m, "running-at-exit", "running")
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if err := cmd.Wait(); err == nil {
		t.Fatal("expected abrupt process termination", logs.String())
	}
	waited = true
	for _, id := range []string{"pending-at-exit", "running-at-exit"} {
		s := waitStatus(t, m, id, "interrupted")
		if s.Report != "" || !strings.Contains(s.Reason, "No automatic retry") {
			t.Fatal(s)
		}
	}
}

func TestTemporaryJournalFailureIsDistinctFromCancel(t *testing.T) {
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	started, release := make(chan struct{}), make(chan struct{})
	m := fakeManager(t, root, db, func(ctx context.Context, _, _, _, _ string) (string, string, error) {
		close(started)
		select {
		case <-release:
			return "findings", model, nil
		case <-ctx.Done():
			return "", model, ctx.Err()
		}
	})
	m.Dispatch(accept(t, m, db, project, hash, "temporary", false), "q", root)
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("runner did not start")
	}
	if _, err := db.Exec("ALTER TABLE native_neon_reviews RENAME TO test_temporary_outage"); err != nil {
		t.Fatal(err)
	}
	s := waitStatus(t, m, "temporary", "unavailable")
	if s.SourceCoverage != runner.NormalSourceCoverage || s.Report != "" {
		t.Fatal(s)
	}
	time.Sleep(400 * time.Millisecond) // span two cancellation-monitor reads
	if _, err := db.Exec("ALTER TABLE test_temporary_outage RENAME TO native_neon_reviews"); err != nil {
		t.Fatal(err)
	}
	close(release)
	waitStatus(t, m, "temporary", "completed")
}

func TestLiveSourceCannotBeVerified(t *testing.T) {
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("invalid live source launched")
		return "", model, nil
	})
	tk := accept(t, m, db, project, hash, "source", false)
	if err := os.Rename(project, project+".moved"); err != nil {
		t.Fatal(err)
	}
	m.Dispatch(tk, "q", root)
	s := waitStatus(t, m, "source", "unverifiable")
	if s.Report != "" || !strings.Contains(s.Reason, "captured project files") {
		t.Fatal(s)
	}
}

func TestCompletedResultPreservedAfterSourceChange(t *testing.T) {
	root, project, hash := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		return "original finding", model, nil
	})
	m.Dispatch(accept(t, m, db, project, hash, "historical", false), "q", root)
	first := waitStatus(t, m, "historical", "completed")
	m.Close()
	if err := os.WriteFile(filepath.Join(project, "ticket.txt"), []byte("new version"), 0600); err != nil {
		t.Fatal(err)
	}
	other := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("retrieval launched Neon")
		return "", model, nil
	})
	after := waitStatus(t, other, "historical", "completed")
	if first != after || after.Report != "original finding" || after.SourceHash != hash {
		t.Fatal(first, after)
	}
}

func TestGuardLaunchAndFallbackCheckTheSameStageState(t *testing.T) {
	for _, mode := range []string{"before-start", "fallback", "refused"} {
		t.Run(mode, func(t *testing.T) {
			root, project, hash := sourceFixture(t)
			if _, err := Configure(root, project, "enable"); err != nil {
				t.Fatal(err)
			}
			db := openFixtureDB(t, filepath.Join(root, "stage.db"))
			m := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
				if mode == "refused" {
					t.Error("launched on refusal")
				}
				return "ok", model, nil
			})
			tk := accept(t, m, db, project, hash, mode, false)
			checks, releases := 0, 0
			before, fallback := m.GuardLaunch(context.Background(), tk, "question", root, func() (func(), error) {
				checks++
				if mode == "refused" {
					return nil, errors.New("stage no longer current")
				}
				return func() { releases++ }, nil
			})
			if mode != "fallback" {
				release, err := before()
				if (err != nil) != (mode == "refused") {
					t.Fatal(err)
				}
				if release != nil {
					release()
				}
			}
			fallback()
			fallback()
			wantReleases := 1
			if mode == "refused" {
				wantReleases = 0
			}
			if checks != 1 || releases != wantReleases {
				t.Fatal(checks, releases)
			}
			if mode == "refused" {
				waitStatus(t, m, mode, "failed")
			} else {
				waitStatus(t, m, mode, "completed")
			}
		})
	}
}
