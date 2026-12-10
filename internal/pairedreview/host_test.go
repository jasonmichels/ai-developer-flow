package pairedreview

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"developeragent/internal/runner"
)

// A workflow can be read from either host after a restart. The saved
// provider and exact prompt belong to the accepting host's original review.
func TestAdvisoryProviderAcrossHosts(t *testing.T) {
	root, project, source := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	type sample struct {
		host, provider, requested, actual, recipient string
		wrap                                         func(string, string) string
	}
	samples := []sample{
		{"codex", "neon", model, model, "Codex", runner.NeonReviewPrompt},
		{"antigravity", "codex", runner.CodexDefaultModel, "", "Antigravity", runner.CodexAdvisoryPrompt},
	}
	managers := make([]*Manager, len(samples))
	hashes := make([]string, len(samples))
	for i, c := range samples {
		m, err := OpenForHost(root, func(_ context.Context, p, q, h, e string) (string, string, error) {
			if p != project || !strings.HasPrefix(q, "Give "+c.recipient+" your independent engineering findings") || !strings.Contains(q, "formal rubric") || e != root {
				return "", "", fmt.Errorf("wrong host inputs")
			}
			hashes[i] = fmt.Sprintf("%x", sha256.Sum256([]byte(c.wrap(q, h))))
			return "Advice from " + c.provider, c.actual, nil
		}, c.host)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(m.Close)
		if err = m.Register("requirements", db); err != nil {
			t.Fatal(err)
		}
		managers[i] = m
		m.Dispatch(accept(t, m, db, project, source, c.host, false), "formal rubric", root)
		m.wg.Wait()
	}
	for _, m := range managers {
		for i, c := range samples {
			got, err := m.Status(context.Background(), "requirements", c.host, 1)
			if err != nil || got.Provider != c.provider || got.RequestedModel != c.requested || got.ActualModel != c.actual || got.Report != "Advice from "+c.provider || got.Status != "completed" || hashes[i] == "" || got.PromptHash != hashes[i] {
				t.Fatalf("%s lookup of %s: %+v, %v", m.provider, c.host, got, err)
			}
		}
	}
}

func TestOptionalCodexSkipAndLegacyNeonRows(t *testing.T) {
	root, project, source := sourceFixture(t)
	if _, err := Configure(root, project, "enable"); err != nil {
		t.Fatal(err)
	}
	db := openFixtureDB(t, filepath.Join(root, "stage.db"))
	legacy := strings.Replace(journal, ", provider TEXT NOT NULL DEFAULT 'neon'", "", 1)
	if _, err := db.Exec(legacy); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO native_neon_reviews(stage,record_id,attempt,input_hash,source_hash,project,generation,owner,state,actual_model,report)
 VALUES('requirements','old',1,'old hash','old source','old project','old gen','old owner','completed',?,'Historical findings')`, model); err != nil {
		t.Fatal(err)
	}
	// If the storage lock fails, the previous schema must still be readable.
	degraded := &Manager{provider: "codex", dbs: map[string]*sql.DB{"requirements": db}}
	assertLegacy := func(m *Manager) {
		t.Helper()
		got, err := m.Status(context.Background(), "requirements", "old", 0)
		if err != nil || got.Status != "completed" || got.Provider != "neon" || got.RequestedModel != model || got.Report != "Historical findings" {
			t.Fatalf("historical result: %+v, %v", got, err)
		}
	}
	assertLegacy(degraded)
	m, err := OpenForHost(root, func(context.Context, string, string, string, string) (string, string, error) {
		return "", "", runner.ErrCodexMissing
	}, "antigravity")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Close)
	if err = m.Register("requirements", db); err != nil {
		t.Fatal(err)
	}
	assertLegacy(m)
	m.Dispatch(accept(t, m, db, project, source, "missing", false), "rubric", root)
	m.wg.Wait()
	got, err := m.Status(context.Background(), "requirements", "missing", 0)
	if err != nil || got.Provider != "codex" || got.Status != "skipped" || !strings.Contains(got.Reason, "Codex CLI") || got.ActualModel != "" {
		t.Fatalf("missing optional provider: %+v, %v", got, err)
	}
}
