package store

import (
	"errors"
	"path/filepath"
	"testing"
	"time"

	"developeragent/internal/model"
)

func TestDurableAtomicApprovalAndConcurrentUpdate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	r := model.Repository{ID: "repo", Name: "Fixture"}
	if err = s.AddRepository(r); err != nil {
		t.Fatal(err)
	}
	task := model.Task{ID: "task", RepositoryID: r.ID, State: model.AwaitingScope, Revision: 1, CreatedAt: time.Now().UTC()}
	artifact := Artifact(task.ID, "requirements", map[string]string{"text": "Approved exact content"})
	if err = s.Create(task, artifact); err != nil {
		t.Fatal(err)
	}
	stale := task
	task.State = model.Planning
	d := model.Decision{Kind: "scope", ArtifactHash: artifact.Hash, Rationale: "Include R1"}
	if err = s.Save(&task, model.AwaitingScope, "human", "Approved scope", &d); err != nil {
		t.Fatal(err)
	}
	stale.State = model.Canceled
	if err = s.Save(&stale, model.AwaitingScope, "human", "Stale cancellation", nil); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected conflict, got %v", err)
	}
	if _, err = s.db.Exec("UPDATE events SET message='rewritten'"); err == nil {
		t.Fatal("audit events were mutable")
	}
	if _, err = s.db.Exec("UPDATE decisions SET artifact_hash='different'"); err == nil {
		t.Fatal("approval hashes were mutable")
	}
	if _, err = s.db.Exec("UPDATE artifacts SET content='different'"); err == nil {
		t.Fatal("artifacts were mutable")
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	detail, err := s.Detail(task.ID)
	if err != nil {
		t.Fatal(err)
	}
	if detail.Task.State != model.Planning || len(detail.Events) != 2 || len(detail.Decisions) != 1 || detail.Decisions[0].ArtifactHash != artifact.Hash || detail.Artifacts[0].Content != artifact.Content {
		t.Fatalf("atomic state/evidence did not survive restart: %+v", detail)
	}
}
func TestExternalOperationCannotDuplicateAfterRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "state.db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.BeginOperation("hash", "task"); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if err = s.BeginOperation("hash", "task"); err == nil {
		t.Fatal("uncertain external mutation retried")
	}
}

func TestRetentionRequiresConfirmationAndKeepsApprovalEvidence(t *testing.T) {
	s, err := Open(filepath.Join(t.TempDir(), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	old := time.Now().UTC().Add(-90 * 24 * time.Hour)
	for _, state := range []model.State{model.Completed, model.Canceled, model.Blocked} {
		task := model.Task{ID: string(state), State: state, Revision: 1, CreatedAt: old, UpdatedAt: old, Checks: []model.Check{{Name: "tests", ExitCode: 0, Stdout: "raw check log", SnapshotHash: "snapshot"}}}
		if err = s.Create(task, Artifact(task.ID, "run_peer_review", "raw agent log"), Artifact(task.ID, "checks", "raw check log"), Artifact(task.ID, "approved_scope", "immutable approval"), Artifact(task.ID, "final_diff", "final source changes")); err != nil {
			t.Fatal(err)
		}
	}
	cutoff := time.Now().Add(-30 * 24 * time.Hour)
	n, err := s.PruneRunLogs(cutoff, false)
	if err != nil || n != 1 {
		t.Fatalf("dry-run: %d %v", n, err)
	}
	var count int
	_ = s.db.QueryRow("SELECT count(*) FROM artifacts").Scan(&count)
	if count != 12 {
		t.Fatal("dry-run deleted evidence")
	}
	n, err = s.PruneRunLogs(cutoff, true)
	if err != nil || n != 1 {
		t.Fatalf("prune: %d %v", n, err)
	}
	_ = s.db.QueryRow("SELECT count(*) FROM artifacts").Scan(&count)
	if count != 10 {
		t.Fatal("unexpected evidence removed", count)
	}
	task, err := s.Task(string(model.Completed))
	if err != nil {
		t.Fatal(err)
	}
	if task.Checks[0].Stdout == "raw check log" || task.Checks[0].ExitCode != 0 || task.Checks[0].SnapshotHash != "snapshot" {
		t.Fatal("retention changed check outcome or retained raw output")
	}
	for _, kind := range []string{"approved_scope", "final_diff"} {
		_ = s.db.QueryRow("SELECT count(*) FROM artifacts WHERE task_id=? AND kind=?", string(model.Completed), kind).Scan(&count)
		if count != 1 {
			t.Fatal("protected evidence removed", kind)
		}
	}
}
