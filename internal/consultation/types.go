// Package consultation records independently answered, read-only Claude questions.
package consultation

import (
	"context"
	"time"

	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

type Reviewer interface {
	Run(context.Context, runner.Request) (runner.Result, error)
}

// EvidenceReader resolves a saved stage without starting or advancing its work.
// Identity represents the exact selected evidence, including its document and
// source identities, and should remain stable across unrelated status updates.
type EvidenceReader interface {
	ResolveConsultationEvidence(context.Context, TaskRef) (TaskEvidence, error)
}

type TaskEvidence struct {
	Identity       string
	RepositoryPath string
	Snapshot       workspace.Snapshot
	Documents      map[string][]byte
	Limitations    []string
	Historical     bool
}

type TaskRef struct {
	Stage string `json:"stage"`
	ID    string `json:"id"`
}

type StartInput struct {
	RequestID        string   `json:"request_id"`
	Question         string   `json:"question"`
	Context          string   `json:"context,omitempty"`
	Task             *TaskRef `json:"task,omitempty"`
	WorkspacePath    string   `json:"workspace_path,omitempty"`
	UseCurrentSource bool     `json:"use_current_source,omitempty"`
}

type ContinueInput struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	RequestID        string `json:"request_id"`
	UserInstruction  string `json:"user_instruction"`
	Question         string `json:"question,omitempty"`
	Context          string `json:"context,omitempty"`
	UseCurrentSource bool   `json:"use_current_source,omitempty"`
	AdditionalCalls  int    `json:"additional_calls,omitempty"`
}

type Answer struct {
	InputHash   string   `json:"input_hash"`
	Answer      string   `json:"answer"`
	Evidence    []string `json:"evidence"`
	Limitations []string `json:"limitations"`
}

type Attempt struct {
	Number          int                      `json:"number"`
	RequestID       string                   `json:"request_id"`
	RequestHash     string                   `json:"request_hash"`
	Question        string                   `json:"question"`
	ContextHash     string                   `json:"context_hash"`
	ContextArtifact string                   `json:"context_artifact"`
	InputHash       string                   `json:"input_hash"`
	TaskIdentity    string                   `json:"task_identity,omitempty"`
	HistoricalTask  bool                     `json:"historical_task,omitempty"`
	RepositoryPath  string                   `json:"repository_path,omitempty"`
	SourceMode      string                   `json:"source_mode"`
	SourceHash      string                   `json:"source_hash,omitempty"`
	OmittedSource   []string                 `json:"omitted_source,omitempty"`
	EvidenceLimits  []string                 `json:"evidence_limits,omitempty"`
	Bundle          workspace.Snapshot       `json:"bundle"`
	UserInstruction string                   `json:"user_instruction,omitempty"`
	AdditionalCalls int                      `json:"additional_calls"`
	Status          string                   `json:"status"`
	LaunchState     string                   `json:"launch_state"`
	ReservedAt      time.Time                `json:"reserved_at"`
	FinishedAt      *time.Time               `json:"finished_at,omitempty"`
	Run             *requirements.Provenance `json:"run,omitempty"`
	AnswerArtifact  string                   `json:"answer_artifact,omitempty"`
	AnswerHash      string                   `json:"answer_hash,omitempty"`
	Error           string                   `json:"error,omitempty"`
}

type Record struct {
	OriginHost       string    `json:"origin_host,omitempty"`
	ID               string    `json:"id"`
	Revision         int64     `json:"revision"`
	CreatedAt        time.Time `json:"created_at"`
	UpdatedAt        time.Time `json:"updated_at"`
	Status           string    `json:"status"`
	Task             *TaskRef  `json:"task,omitempty"`
	WorkspacePath    string    `json:"workspace_path,omitempty"`
	UseCurrentSource bool      `json:"use_current_source,omitempty"`
	Allowance        int       `json:"allowance"`
	Used             int       `json:"used"`
	Uncertain        int       `json:"uncertain"`
	Attempts         []Attempt `json:"attempts"`
	Freshness        string    `json:"freshness,omitempty"`
	FreshnessNote    string    `json:"freshness_note,omitempty"`
	Answer           *Answer   `json:"answer,omitempty"`
	Error            string    `json:"error,omitempty"`
}
