package workflowcatalog

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"time"

	"developeragent/internal/runner"
)

const findQuery = `WITH RECURSIVE leaves AS (
	SELECT id, revision, status,
		coalesce(json_extract(document, '$.gate'), '') AS gate,
		coalesce(json_extract(document, '$.repository_path'), '') AS project,
		coalesce(json_extract(document, '$.previous_id'), '') AS previous_id,
		json_extract(document, '$.updated_at') AS updated_at
	FROM req.requirements_reviews
	WHERE status <> 'superseded' AND coalesce(json_extract(document, '$.superseded_by'), '') = ''
		AND (?1 = 'all' OR coalesce(json_extract(document, '$.repository_path'), '') = ?2)
), ancestry(leaf, ancestor, previous_id, depth) AS (
	SELECT id, id, previous_id, 0 FROM leaves
	UNION ALL
	SELECT a.leaf, p.id, coalesce(json_extract(p.document, '$.previous_id'), ''), a.depth + 1
	FROM ancestry a JOIN req.requirements_reviews p ON p.id = a.previous_id
	WHERE json_extract(p.document, '$.superseded_by') = a.ancestor AND a.depth < 256
), tasks AS (
	SELECT a.ancestor AS root, coalesce(m.title, '') AS title, r.project,
		r.id AS req_id, r.revision AS req_revision, r.status AS req_status, r.gate, r.updated_at AS req_at,
		p.id AS plan_id, p.revision AS plan_revision,
		json_extract(p.document, '$.status') AS plan_status, json_extract(p.document, '$.updated_at') AS plan_at,
		i.id AS impl_id, i.revision AS impl_revision,
		json_extract(i.document, '$.status') AS impl_status, json_extract(i.document, '$.updated_at') AS impl_at,
		coalesce(m.stop_after, '') AS stop_after, coalesce(m.paused, 0) AS paused, m.updated_at AS intent_at
	FROM ancestry a JOIN leaves r ON r.id = a.leaf
	LEFT JOIN plan.plans p ON p.requirements_root = a.ancestor
	LEFT JOIN impl.implementations i ON i.requirements_root = a.ancestor
	LEFT JOIN main.intents m ON m.requirements_root = a.ancestor
	WHERE a.previous_id = ''
), ranked AS (
	SELECT *, max(coalesce(julianday(req_at), 0), coalesce(julianday(plan_at), 0),
		coalesce(julianday(impl_at), 0), coalesce(julianday(intent_at), 0)) AS activity
	FROM tasks
	WHERE ?3 = '' OR instr(lower(title), lower(?3)) > 0 OR instr(lower(project), lower(?3)) > 0
		OR instr(root, lower(?3)) > 0 OR instr(req_id, lower(?3)) > 0
		OR instr(plan_id, lower(?3)) > 0 OR instr(impl_id, lower(?3)) > 0
)
SELECT root, title, project, req_id, req_revision, req_status, gate, req_at,
	plan_id, plan_revision, plan_status, plan_at, impl_id, impl_revision, impl_status, impl_at,
	stop_after, paused, intent_at, activity
FROM ranked
WHERE ?4 = '' OR activity < ?5 OR (activity = ?5 AND root > ?4)
ORDER BY activity DESC, root ASC LIMIT ?6`

type cursor struct {
	Root     string  `json:"root"`
	Activity float64 `json:"activity"`
	Filter   string  `json:"filter"`
}

func (s *Service) Find(ctx context.Context, in FindInput) (Page, error) {
	var out Page
	if in.Scope == "" {
		in.Scope = "project"
	}
	switch in.Scope {
	case "project":
		if in.RepositoryPath == "" {
			return out, errors.New("project scope requires repository_path; explicitly choose context-only or all to broaden search")
		}
	case "all", "context-only":
		if in.RepositoryPath != "" {
			return out, errors.New("repository_path is only valid with project scope")
		}
	default:
		return out, errors.New("scope must be project, context-only, or all")
	}
	project, err := canonicalProject(in.RepositoryPath)
	if err != nil {
		return out, err
	}
	in.Query = strings.TrimSpace(in.Query)
	if len(in.Query) > 256 {
		return out, errors.New("workflow search query exceeds 256 bytes")
	}
	if in.Limit == 0 {
		in.Limit = 20
	}
	if in.Limit < 1 || in.Limit > 50 {
		return out, errors.New("workflow search limit must be between 1 and 50")
	}
	filter := fingerprint([3]string{in.Scope, project, in.Query})
	c := cursor{Filter: filter}
	if in.Cursor != "" {
		if len(in.Cursor) > 512 {
			return out, errors.New("invalid workflow search cursor")
		}
		body, decodeErr := base64.RawURLEncoding.DecodeString(in.Cursor)
		var prior cursor
		if decodeErr != nil || json.Unmarshal(body, &prior) != nil || !validID(prior.Root) || prior.Filter != filter ||
			math.IsNaN(prior.Activity) || math.IsInf(prior.Activity, 0) || prior.Activity < 0 || prior.Activity > 6e6 {
			return out, errors.New("invalid workflow search cursor for this query")
		}
		c = prior
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.conn.QueryContext(ctx, findQuery, in.Scope, project, in.Query, c.Root, c.Activity, in.Limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	out.Tasks = make([]Task, 0, in.Limit)
	for rows.Next() {
		if len(out.Tasks) == in.Limit {
			body, err := json.Marshal(c)
			if err != nil {
				return Page{}, err
			}
			out.NextCursor = base64.RawURLEncoding.EncodeToString(body)
			break
		}
		task, activity, err := scanTask(rows)
		if err != nil {
			return Page{}, err
		}
		out.Tasks = append(out.Tasks, task)
		c.Root, c.Activity = task.RequirementsRoot, activity
	}
	return out, rows.Err()
}

func scanTask(rows *sql.Rows) (Task, float64, error) {
	var t Task
	var reqAt string
	var plan, impl stageColumns
	var intentAt sql.NullString
	var activity float64
	err := rows.Scan(&t.RequirementsRoot, &t.Title, &t.RepositoryPath,
		&t.Requirements.ID, &t.Requirements.Revision, &t.Requirements.Status, &t.Requirements.Gate, &reqAt,
		&plan.id, &plan.revision, &plan.status, &plan.updatedAt,
		&impl.id, &impl.revision, &impl.status, &impl.updatedAt,
		&t.StopAfter, &t.Paused, &intentAt, &activity)
	if err != nil {
		return t, 0, err
	}
	if !validID(t.RequirementsRoot) || !validID(t.Requirements.ID) {
		return t, 0, errors.New("native requirements metadata has an invalid identity")
	}
	t.Requirements.UpdatedAt, err = time.Parse(time.RFC3339Nano, reqAt)
	if err != nil {
		return t, 0, err
	}
	t.Plan, err = plan.stage()
	if err != nil {
		return t, 0, err
	}
	t.Implementation, err = impl.stage()
	if err != nil {
		return t, 0, err
	}
	t.UpdatedAt = t.Requirements.UpdatedAt
	for _, stage := range []*Stage{t.Plan, t.Implementation} {
		if stage != nil && stage.UpdatedAt.After(t.UpdatedAt) {
			t.UpdatedAt = stage.UpdatedAt
		}
	}
	if intentAt.Valid {
		at, err := time.Parse(time.RFC3339Nano, intentAt.String)
		if err != nil {
			return t, 0, err
		}
		if at.After(t.UpdatedAt) {
			t.UpdatedAt = at
		}
	}
	t.ProjectName = "Context-only"
	if t.RepositoryPath != "" {
		t.ProjectName = runner.Redact(filepath.Base(t.RepositoryPath))
	}
	if t.Title == "" {
		t.Title = t.ProjectName + " · " + t.RequirementsRoot[:8]
	}
	return t, activity, nil
}

type stageColumns struct {
	id, status, updatedAt sql.NullString
	revision              sql.NullInt64
}

func (c stageColumns) stage() (*Stage, error) {
	if !c.id.Valid {
		return nil, nil
	}
	at, err := time.Parse(time.RFC3339Nano, c.updatedAt.String)
	if err != nil {
		return nil, err
	}
	return &Stage{ID: c.id.String, Revision: c.revision.Int64, Status: c.status.String, UpdatedAt: at}, nil
}

func fingerprint(value any) string {
	body, _ := json.Marshal(value)
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}
