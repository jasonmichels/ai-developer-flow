package store

import (
	"encoding/json"
	"time"

	"developeragent/internal/model"
)

// PruneRunLogs expires only raw run/check output for human-completed tasks.
// Immutable approvals, source/plan artifacts, final diffs and event history stay.
// Dry-run is the CLI default; mutation requires an explicit operator flag.
func (s *Store) PruneRunLogs(cutoff time.Time, confirm bool) (int, error) {
	tasks, err := s.Tasks()
	if err != nil {
		return 0, err
	}
	count := 0
	for _, task := range tasks {
		if task.State != model.Completed || !task.UpdatedAt.Before(cutoff) {
			continue
		}
		var logs int
		if err = s.db.QueryRow("SELECT count(*) FROM artifacts WHERE task_id=? AND (kind GLOB 'run_*' OR kind='checks')", task.ID).Scan(&logs); err != nil {
			return count, err
		}
		if logs == 0 {
			continue
		}
		count++
		if !confirm {
			continue
		}
		tx, er := s.db.Begin()
		if er != nil {
			return count, er
		}
		old := task.Revision
		task.Revision++
		task.UpdatedAt = time.Now().UTC()
		for i := range task.Checks {
			task.Checks[i].Stdout = "Raw output expired by the operator's retention policy; exit code and snapshot hash retained."
			task.Checks[i].Stderr = ""
		}
		b, er := json.Marshal(task)
		if er == nil {
			var rows int64
			result, e := tx.Exec("UPDATE tasks SET revision=?,document=? WHERE id=? AND revision=?", task.Revision, b, task.ID, old)
			er = e
			if er == nil {
				rows, er = result.RowsAffected()
				if er == nil && rows != 1 {
					er = ErrConflict
				}
			}
		}
		if er == nil {
			_, er = tx.Exec("DELETE FROM artifacts WHERE task_id=? AND (kind GLOB 'run_*' OR kind='checks')", task.ID)
		}
		if er == nil {
			_, er = tx.Exec("INSERT INTO events(task_id,at,actor,from_state,to_state,message) VALUES(?,?,?,?,?,?)", task.ID, task.UpdatedAt.Format(time.RFC3339Nano), "human", task.State, task.State, "Operator explicitly pruned expired raw run/check logs; approvals, snapshots and final results retained")
		}
		if er != nil {
			tx.Rollback()
			return count, er
		}
		if er = tx.Commit(); er != nil {
			return count, er
		}
	}
	return count, nil
}
