package workflowmcp

import (
	"context"
	"database/sql"
	"errors"
	"testing"

	"developeragent/internal/pairedreview"
	"developeragent/internal/runner"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	_ "modernc.org/sqlite"
)

func TestNeonLookupOnlyAndInputValidation(t *testing.T) {
	ctx := context.Background()
	manager, err := pairedreview.Open(t.TempDir(), func(context.Context, string, string, string, string) (string, string, error) {
		return "", "", errors.New("status must never call a reviewer")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Close()
	cs := neonClient(t, manager)
	query := map[string]any{"id": "old-id", "stage": "plan", "attempt": 2}
	unreg := call[pairedreview.Status](t, ctx, cs, "neon_status", query)
	if unreg.Status != "unavailable" || unreg.SourceCoverage != runner.NormalSourceCoverage {
		t.Fatal(unreg)
	}
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)
	if err = manager.Register("planning", db); err != nil {
		t.Fatal(err)
	}
	out := call[pairedreview.Status](t, ctx, cs, "neon_status", map[string]any{"id": "old-id", "stage": "plan", "attempt": 2})
	if out.Status != "no_record" || out.Stage != "planning" || out.Attempt != 2 || out.SourceCoverage != runner.NormalSourceCoverage {
		t.Fatalf("unexpected status: %+v", out)
	}
	for _, args := range []map[string]any{{"stage": "other", "id": "x"}, {"stage": "planning", "id": "x", "attempt": -1}, {"stage": "planning", "id": "x", "wait_seconds": 21}, {"stage": "requirements", "id": ""}} {
		res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "neon_status", Arguments: args})
		if err == nil && !res.IsError {
			t.Fatalf("accepted invalid args: %#v", args)
		}
	}
}

func neonClient(t *testing.T, manager *pairedreview.Manager) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	s := mcp.NewServer(&mcp.Implementation{Name: "lookup-test", Version: "1"}, nil)
	RegisterNeonStatus(s, manager)
	st, ct := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ss.Close() })
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "client", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cs.Close() })
	return cs
}

func TestNeonStatusStorageFaultsAreStructured(t *testing.T) {
	ctx := context.Background()
	q := map[string]any{"stage": "requirements", "id": "test", "attempt": 1}
	nilClient := neonClient(t, nil)
	assertUnavailable := func(c *mcp.ClientSession) {
		t.Helper()
		got := call[pairedreview.Status](t, ctx, c, "neon_status", q)
		if got.Status != "unavailable" || got.SourceCoverage != runner.NormalSourceCoverage || got.RecordID != "test" || got.Attempt != 1 || got.RequestedModel != runner.NeonHighModel {
			t.Fatal(got)
		}
	}
	assertUnavailable(nilClient)
	m, err := pairedreview.Open(t.TempDir(), func(context.Context, string, string, string, string) (string, string, error) {
		return "", "", errors.New("unexpected runner")
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	c := neonClient(t, m)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err := m.Register("requirements", db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("DROP TABLE native_neon_reviews"); err != nil {
		t.Fatal(err)
	}
	assertUnavailable(c)
	db.Close()
	if err := m.Register("planning", db); err == nil {
		t.Fatal("expected registration error")
	}
	out := call[pairedreview.Status](t, ctx, c, "neon_status", map[string]any{"stage": "planning", "id": "test"})
	if out.Status != "unavailable" {
		t.Fatal(out)
	}
}
