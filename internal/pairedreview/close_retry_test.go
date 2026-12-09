package pairedreview

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

// Run the stop action after SQLite rejects a write and before the caller can
// retry. This exercises the retry ordering without depending on backoff timing.
type closeFaultConnector struct {
	dbDriver driver.Driver
	path     string
	onFault  func()
}

func (c closeFaultConnector) Driver() driver.Driver { return c.dbDriver }

func (c closeFaultConnector) Connect(context.Context) (driver.Conn, error) {
	conn, err := c.dbDriver.Open(c.path)
	if err != nil {
		return nil, err
	}
	return closeFaultConn{conn, c.onFault}, nil
}

type closeFaultConn struct {
	driver.Conn
	onFault func()
}

func (c closeFaultConn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	result, err := c.Conn.(driver.ExecerContext).ExecContext(ctx, query, args)
	if err != nil && strings.Contains(err.Error(), "injected write failure") {
		c.onFault()
	}
	return result, err
}

func TestCloseDoesNotRetryStaleInterruption(t *testing.T) {
	testInterruptionWriteFailure(t, true)
}

func TestStatusRecoversCancellationDuringOwnerExitWrite(t *testing.T) {
	testInterruptionWriteFailure(t, false)
}

func testInterruptionWriteFailure(t *testing.T, faultDuringClose bool) {
	t.Helper()
	root, project, source := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "stage.db")
	peerDB := openFixtureDB(t, path)
	run := func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("shutdown or status lookup launched a provider")
		return "", "", nil
	}
	peer := fakeManager(t, root, peerDB, run)
	const id = "shutdown-retry"
	var faultSeen bool
	faultDB := sql.OpenDB(closeFaultConnector{peerDB.Driver(), path, func() {
		faultSeen = true
		if err := publishCutoff(t.Context(), root, "requirements", id, 1, SupersededReason); err != nil {
			t.Errorf("publish cancellation: %v", err)
		}
	}})
	t.Cleanup(func() { faultDB.Close() })
	owner := fakeManager(t, root, faultDB, run)
	ownerDB := faultDB
	if !faultDuringClose {
		owner, peer = peer, owner
		ownerDB = peerDB
	}
	ticket := accept(t, owner, ownerDB, project, source, id, false)
	injectWriteFault(t, peerDB, "interrupted", 1)

	if faultDuringClose {
		owner.Close()
	} else {
		// Simulate an owner that disappeared with a pending row.
		owner.release()
	}
	got, err := peer.Status(t.Context(), ticket.Stage, id, ticket.Attempt)
	if !faultSeen {
		t.Fatal("fixture did not encounter the injected interruption-write failure")
	}
	if err != nil || got.Status != "canceled" || got.Reason != SupersededReason || got.Report != "" {
		t.Fatalf("peer status after shutdown = %+v, %v", got, err)
	}
	// A lookup that encountered the write fault can report the new cutoff
	// immediately. The next lookup can persist it after the fault clears.
	if !faultDuringClose {
		if _, err := peer.Status(t.Context(), ticket.Stage, id, ticket.Attempt); err != nil {
			t.Fatal(err)
		}
	}
	var state, reason string
	if err := peerDB.QueryRow("SELECT state,reason FROM native_neon_reviews WHERE record_id=?", id).Scan(&state, &reason); err != nil {
		t.Fatal(err)
	}
	if state != "canceled" || reason != SupersededReason {
		t.Fatalf("persisted state=%q reason=%q", state, reason)
	}
}

func TestCloseStopsVisitingRowsAtDeadline(t *testing.T) {
	root, project, source := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	owner := fakeManager(t, root, db, func(context.Context, string, string, string, string) (string, string, error) {
		t.Error("unexpected provider launch")
		return "", "", nil
	})
	for _, id := range []string{"one", "two", "three"} {
		accept(t, owner, db, project, source, id, false)
	}
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		var visited int
		owner.visitActiveOnClose(ctx, "requirements", db, func(Ticket, string) {
			visited++
			// Let the stage deadline expire while handling the first row.
			<-ctx.Done()
		})
		if visited != 1 || ctx.Err() != context.DeadlineExceeded {
			t.Fatalf("visited %d of 3 rows, ctx.Err() = %v", visited, ctx.Err())
		}
	})
}
