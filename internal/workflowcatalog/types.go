// Package workflowcatalog discovers existing stages and records user intent.
// The stage services retain authority over freshness, ownership, and execution.
package workflowcatalog

import "time"

type FindInput struct {
	Scope          string `json:"scope,omitempty"`
	RepositoryPath string `json:"repository_path,omitempty"`
	Query          string `json:"query,omitempty"`
	Limit          int    `json:"limit,omitempty"`
	Cursor         string `json:"cursor,omitempty"`
}

type Stage struct {
	ID        string    `json:"id"`
	Revision  int64     `json:"revision"`
	Status    string    `json:"status"`
	Gate      string    `json:"gate,omitempty"`
	UpdatedAt time.Time `json:"updated_at"`
}

type Task struct {
	RequirementsRoot string    `json:"requirements_root"`
	Title            string    `json:"title"`
	RepositoryPath   string    `json:"repository_path,omitempty"`
	ProjectName      string    `json:"project_name"`
	Requirements     Stage     `json:"requirements"`
	Plan             *Stage    `json:"plan,omitempty"`
	Implementation   *Stage    `json:"implementation,omitempty"`
	StopAfter        string    `json:"stop_after,omitempty"`
	Paused           bool      `json:"paused"`
	UpdatedAt        time.Time `json:"updated_at"`
}

type Page struct {
	Tasks      []Task `json:"tasks"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type StatusInput struct {
	RequirementsID string `json:"requirements_id"`
	RepositoryPath string `json:"repository_path,omitempty"`
}

type RecordIntentInput struct {
	RequirementsID       string `json:"requirements_id"`
	RequirementsRevision int64  `json:"requirements_revision"`
	RepositoryPath       string `json:"repository_path,omitempty"`
	ExpectedRevision     int64  `json:"expected_revision"`
	RequestID            string `json:"request_id"`
	Action               string `json:"action"`
	Title                string `json:"title,omitempty"`
	StopAfter            string `json:"stop_after,omitempty"`
	UserInstruction      string `json:"user_instruction"`
}

type Intent struct {
	Revision                  int64     `json:"revision"`
	RequirementsRoot          string    `json:"requirements_root"`
	RequirementsID            string    `json:"requirements_id"`
	RequirementsRevision      int64     `json:"requirements_revision"`
	RepositoryPath            string    `json:"repository_path,omitempty"`
	Title                     string    `json:"title,omitempty"`
	StopAfter                 string    `json:"stop_after"`
	Paused                    bool      `json:"paused"`
	LastInstruction           string    `json:"last_instruction,omitempty"`
	ImplementationInstruction string    `json:"implementation_instruction,omitempty"`
	AuthorizationCurrent      bool      `json:"authorization_current"`
	Reason                    string    `json:"reason,omitempty"`
	UpdatedAt                 time.Time `json:"updated_at,omitempty"`
}
