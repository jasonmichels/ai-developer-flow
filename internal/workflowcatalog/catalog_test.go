package workflowcatalog

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"developeragent/internal/implementation"
	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/runner"
)

type offlineReviewer struct{}

func (offlineReviewer) Run(context.Context, runner.Request) (runner.Result, error) {
	panic("catalog operations must not start a reviewer")
}

func fixture(t *testing.T) (string, *requirements.Service, *Service) {
	t.Helper()
	data := t.TempDir()
	reader := offlineReviewer{}
	req, err := requirements.Open(data, reader)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = req.Close() })
	plan, err := planning.Open(filepath.Join(data, "planning"), reader, req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = plan.Close() })
	impl, err := implementation.Open(filepath.Join(data, "implementation"), reader, plan)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = impl.Close() })
	catalog, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = catalog.Close() })
	return data, req, catalog
}

func begin(t *testing.T, s *requirements.Service, path, previous, body string) requirements.Record {
	t.Helper()
	r, err := s.Begin(context.Background(), requirements.BeginInput{RepositoryPath: path, PreviousID: previous, Context: body})
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func seedStage(t *testing.T, path, statement string, args ...any) {
	t.Helper()
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec(statement, args...); err != nil {
		t.Fatal(err)
	}
}

func TestFindGroupsExistingStagesAndScopesMetadata(t *testing.T) {
	ctx := context.Background()
	data, req, catalog := fixture(t)
	a, b := t.TempDir(), t.TempDir()
	root := begin(t, req, a, "", "private old ticket body")
	other := begin(t, req, b, "", "private other ticket body")
	standalone := begin(t, req, "", "", "private standalone body")
	current := begin(t, req, a, root.ID, "private revised ticket body")
	const planID = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const implID = "0123456789abcdef0123456789abcdef"
	type stageDoc struct {
		Status    string    `json:"status"`
		UpdatedAt time.Time `json:"updated_at"`
		Body      string    `json:"body"`
	}
	planDoc, _ := json.Marshal(stageDoc{"agreed", time.Now().Add(time.Hour).UTC(), "private plan body"})
	implDoc, _ := json.Marshal(stageDoc{"ready", time.Now().Add(2 * time.Hour).UTC(), "private implementation body"})
	seedStage(t, filepath.Join(data, "planning", "plans.db"), "INSERT INTO plans VALUES (?, ?, ?, ?)", planID, 4, root.ID, planDoc)
	seedStage(t, filepath.Join(data, "implementation", "implementations.db"), "INSERT INTO implementations VALUES (?, ?, ?, ?, ?)", implID, 9, root.ID, planID, implDoc)
	if _, err := catalog.RecordIntent(ctx, RecordIntentInput{
		RequirementsID: current.ID, RequirementsRevision: current.Revision, RepositoryPath: a, RequestID: "label",
		Action: "configure", Title: "Customer fix\n sk-TEST_NOT_REAL_123456789", UserInstruction: "Use the private task title.",
	}); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "project-link")
	if err := os.Symlink(a, alias); err != nil {
		t.Fatal(err)
	}
	page, err := catalog.Find(ctx, FindInput{RepositoryPath: alias})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Tasks) != 1 || page.NextCursor != "" {
		t.Fatalf("project returned wrong lineages: %+v", page)
	}
	task := page.Tasks[0]
	if task.RequirementsRoot != root.ID || task.Requirements.ID != current.ID || task.Requirements.Revision != current.Revision ||
		task.Plan == nil || task.Plan.ID != planID || task.Plan.Status != "agreed" || task.Implementation == nil ||
		task.Implementation.Revision != 9 || task.Implementation.Status != "ready" || task.Title != "Customer fix [REDACTED]" {
		t.Fatalf("wrong summary: %+v", task)
	}
	encoded, _ := json.Marshal(page)
	for _, omit := range []string{"private revised ticket body", "private plan body", "private implementation body", "sk-TEST", "last_instruction", "implementation_instruction", "context_hash"} {
		if strings.Contains(string(encoded), omit) {
			t.Errorf("catalog leaked %q: %s", omit, encoded)
		}
	}
	page, err = catalog.Find(ctx, FindInput{Scope: "context-only"})
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].Requirements.ID != standalone.ID {
		t.Fatalf("context-only scope = %+v, %v", page, err)
	}
	var roots []string
	var cursor string
	for i := 0; i < 3; i++ {
		page, err = catalog.Find(ctx, FindInput{Scope: "all", Limit: 1, Cursor: cursor})
		if err != nil || len(page.Tasks) != 1 {
			t.Fatalf("page %d = %+v, %v", i, page, err)
		}
		roots = append(roots, page.Tasks[0].RequirementsRoot)
		cursor = page.NextCursor
		if cursor == "" && i != 2 {
			t.Fatalf("missing cursor after page %d", i)
		}
		if i == 0 {
			if _, err := catalog.Find(ctx, FindInput{RepositoryPath: a, Cursor: cursor}); err == nil {
				t.Fatal("cursor accepted in another scope")
			}
		}
	}
	if roots[0] != root.ID || !slices.Contains(roots[1:], standalone.ID) || !slices.Contains(roots[1:], other.ID) || cursor != "" {
		t.Fatalf("wrong newest-first pagination: %v, cursor %q", roots, cursor)
	}
	page, err = catalog.Find(ctx, FindInput{RepositoryPath: a, Query: "customer FIX"})
	if err != nil || len(page.Tasks) != 1 || page.Tasks[0].RequirementsRoot != root.ID {
		t.Fatalf("title search = %+v, %v", page, err)
	}
	if _, err := catalog.Find(ctx, FindInput{}); err == nil {
		t.Fatal("empty default path silently broadened scope")
	}
	if _, err := catalog.conn.ExecContext(ctx, "UPDATE req.requirements_reviews SET status = 'canceled'"); err == nil {
		t.Fatal("catalog connection can write a native stage")
	}
	canceled, stop := context.WithCancel(ctx)
	stop()
	if _, err := catalog.Find(canceled, FindInput{RepositoryPath: a}); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled lookup did not stop: %v", err)
	}
	if next, err := catalog.Find(ctx, FindInput{RepositoryPath: a}); err != nil || len(next.Tasks) != 1 {
		t.Fatalf("canceled lookup lost the attachment: %+v, %v", next, err)
	}
}

func TestAuthorizationPersistsAcrossClientsAndRequiresExactScope(t *testing.T) {
	ctx := context.Background()
	data, req, catalog := fixture(t)
	project := t.TempDir()
	first := begin(t, req, project, "", "Implement the bounded feature described here.")
	status := StatusInput{RequirementsID: first.ID, RepositoryPath: project}
	empty, err := catalog.Status(ctx, status)
	if err != nil || empty.Revision != 0 || empty.AuthorizationCurrent || empty.StopAfter != "plan" {
		t.Fatalf("old record acquired intent: %+v, %v", empty, err)
	}
	const approval = "Review this ticket, then implement the agreed in-scope plan."
	grant := RecordIntentInput{RequirementsID: first.ID, RequirementsRevision: first.Revision, RepositoryPath: project,
		RequestID: "authorize", Action: "authorize", StopAfter: "handoff", UserInstruction: approval}
	intent, err := catalog.RecordIntent(ctx, grant)
	if err != nil || intent.Revision != 1 || !intent.AuthorizationCurrent || intent.ImplementationInstruction != approval {
		t.Fatalf("not authorized: %+v, %v", intent, err)
	}
	fresh, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer fresh.Close()
	current, err := fresh.Status(ctx, status)
	if err != nil || current.ImplementationInstruction != approval || current.Revision != intent.Revision {
		t.Fatalf("fresh client lost intent: %+v, %v", current, err)
	}
	if same, err := fresh.RecordIntent(ctx, grant); err != nil || same.Revision != 1 {
		t.Fatalf("deduplication changed state: %+v, %v", same, err)
	}
	wrong := grant
	wrong.UserInstruction = "This is different content."
	if _, err := fresh.RecordIntent(ctx, wrong); err == nil {
		t.Fatal("request ID reused with changed authority")
	}
	for _, step := range []struct {
		action, quote string
		paused, grant bool
	}{
		{"pause", "Pause here.", true, false},
		{"resume", "Resume this task.", false, true},
		{"revoke", "I withdraw permission to edit.", true, false},
		{"resume", "Resume planning only.", false, false},
	} {
		in := RecordIntentInput{RequirementsID: first.ID, RequirementsRevision: first.Revision, RepositoryPath: project,
			ExpectedRevision: current.Revision, RequestID: step.quote, Action: step.action, UserInstruction: step.quote}
		current, err = fresh.RecordIntent(ctx, in)
		if err != nil || current.Paused != step.paused || current.AuthorizationCurrent != step.grant ||
			(current.ImplementationInstruction == approval) != step.grant {
			t.Fatalf("%s: %+v, %v", step.action, current, err)
		}
	}
	if same, err := fresh.RecordIntent(ctx, grant); err != nil || same.AuthorizationCurrent {
		t.Fatalf("replay restored revoked authority: %+v, %v", same, err)
	}
	grant.RequestID = "authorize-again"
	if _, err := fresh.RecordIntent(ctx, grant); !errors.Is(err, ErrConflict) {
		t.Fatalf("stale CAS was not rejected: %v", err)
	}
	grant.ExpectedRevision = current.Revision
	current, err = fresh.RecordIntent(ctx, grant)
	if err != nil || !current.AuthorizationCurrent {
		t.Fatalf("fresh authorization failed: %+v, %v", current, err)
	}
	// Change only stage bookkeeping, as status/review does for the same immutable input.
	seedStage(t, filepath.Join(data, "requirements.db"), `UPDATE requirements_reviews
		SET revision = revision + 1, document = json_set(document, '$.revision', revision + 1) WHERE id = ?`, first.ID)
	current, err = fresh.Status(ctx, status)
	if err != nil || current.RequirementsRevision != first.Revision+1 || !current.AuthorizationCurrent {
		t.Fatalf("same-input review progress changed authorization: %+v, %v", current, err)
	}
	latest := begin(t, req, project, first.ID, "Materially changed requirements.")
	if _, err := fresh.Status(ctx, status); err == nil {
		t.Fatal("superseded input still available for resumption")
	}
	status.RequirementsID = latest.ID
	current, err = fresh.Status(ctx, status)
	if err != nil || current.RequirementsRoot != first.ID || current.AuthorizationCurrent || current.ImplementationInstruction != "" || current.LastInstruction != "" {
		t.Fatalf("new input inherited earlier scope authorization: %+v, %v", current, err)
	}
	status.RepositoryPath = t.TempDir()
	if _, err := fresh.Status(ctx, status); err == nil {
		t.Fatal("accepted a different target")
	}
}

func TestConcurrentClientsCannotOverwriteTheSameIntentRevision(t *testing.T) {
	ctx := context.Background()
	data, req, first := fixture(t)
	second, err := Open(data)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	project := t.TempDir()
	r := begin(t, req, project, "", "Implement only the selected change.")
	base := RecordIntentInput{RequirementsID: r.ID, RequirementsRevision: r.Revision, RepositoryPath: project,
		RequestID: "initial", Action: "authorize", StopAfter: "handoff", UserInstruction: "Implement the agreed plan."}
	initial, err := first.RecordIntent(ctx, base)
	if err != nil || !initial.AuthorizationCurrent {
		t.Fatalf("save grant: %+v, %v", initial, err)
	}
	start := make(chan struct{})
	done := make(chan error, 2)
	for i, client := range []*Service{first, second} {
		go func() {
			<-start
			in := RecordIntentInput{RequirementsID: r.ID, RequirementsRevision: r.Revision, RepositoryPath: project,
				ExpectedRevision: initial.Revision, RequestID: []string{"pause-first", "pause-second"}[i],
				Action: "pause", UserInstruction: "Pause this work."}
			_, err := client.RecordIntent(ctx, in)
			done <- err
		}()
	}
	close(start)
	ok, conflicts := 0, 0
	for range 2 {
		switch err := <-done; {
		case err == nil:
			ok++
		case errors.Is(err, ErrConflict):
			conflicts++
		default:
			t.Fatal(err)
		}
	}
	if ok != 1 || conflicts != 1 {
		t.Fatalf("duplicate CAS succeeded: successes=%d conflicts=%d", ok, conflicts)
	}
	latest, err := second.Status(ctx, StatusInput{RequirementsID: r.ID, RepositoryPath: project})
	if err != nil || latest.Revision != initial.Revision+1 || !latest.Paused || latest.AuthorizationCurrent {
		t.Fatalf("pause did not survive the race: %+v, %v", latest, err)
	}
}
