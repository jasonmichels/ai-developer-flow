// Package requirements coordinates independent requirements reviews without
// taking ownership of the user's Codex conversation or working files.
package requirements

import (
	"context"
	"time"

	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

type Reviewer interface {
	Run(context.Context, runner.Request) (runner.Result, error)
}

type BeginInput struct {
	Context        string `json:"context"`
	RepositoryPath string `json:"repository_path,omitempty"`
	PreviousID     string `json:"previous_id,omitempty"`
}

type ReviewInput struct {
	ID              string `json:"id"`
	CodexAssessment string `json:"codex_assessment"`
}

type ReconcileInput struct {
	ID               string     `json:"id"`
	ExpectedRevision int64      `json:"expected_revision"`
	FinalAssessment  string     `json:"final_assessment"`
	Gate             string     `json:"gate"`
	Decisions        []Decision `json:"decisions"`
}

type Concern struct {
	ID       string `json:"id"`
	Summary  string `json:"summary"`
	Evidence string `json:"evidence"`
}

type Assessment struct {
	Report   string    `json:"report"`
	Gate     string    `json:"gate"`
	Concerns []Concern `json:"concerns"`
}

type Decision struct {
	ConcernID   string `json:"concern_id"`
	Disposition string `json:"disposition"`
	Rationale   string `json:"rationale"`
}

type Artifacts struct {
	Context string `json:"context"`
	Skill   string `json:"skill"`
	Codex   string `json:"codex,omitempty"`
	Claude  string `json:"claude,omitempty"`
	Final   string `json:"final,omitempty"`
}

// Record exposes the evidence needed by the current Codex conversation. The
// service does not interpret READY TO PLAN as human implementation approval.
type Record struct {
	OriginHost       string             `json:"origin_host,omitempty"`
	ID               string             `json:"id"`
	Revision         int64              `json:"revision"`
	Status           string             `json:"status"`
	CreatedAt        time.Time          `json:"created_at"`
	UpdatedAt        time.Time          `json:"updated_at"`
	PreviousID       string             `json:"previous_id,omitempty"`
	SupersededBy     string             `json:"superseded_by,omitempty"`
	RepositoryPath   string             `json:"repository_path,omitempty"`
	Context          string             `json:"context"`
	ContextHash      string             `json:"context_hash"`
	SkillHash        string             `json:"skill_hash"`
	Snapshot         workspace.Snapshot `json:"snapshot"`
	AssessmentHost   string             `json:"assessment_host,omitempty"`
	ReconciledBy     string             `json:"reconciled_by,omitempty"`
	CodexAssessment  string             `json:"codex_assessment,omitempty"`
	ClaudeAssessment *Assessment        `json:"claude_assessment,omitempty"`
	FinalAssessment  string             `json:"final_assessment,omitempty"`
	Gate             string             `json:"gate,omitempty"`
	Decisions        []Decision         `json:"decisions,omitempty"`
	Error            string             `json:"error,omitempty"`
	Run              *Provenance        `json:"run,omitempty"`
	Artifacts        Artifacts          `json:"artifacts"`
}

// Provenance intentionally excludes raw provider output and credentials.
type Provenance struct {
	Provider       string        `json:"provider"`
	CLIPath        string        `json:"cli_path,omitempty"`
	Version        string        `json:"version,omitempty"`
	StartedAt      time.Time     `json:"started_at"`
	Duration       time.Duration `json:"duration"`
	ExitCode       int           `json:"exit_code"`
	Completed      bool          `json:"completed"`
	TimedOut       bool          `json:"timed_out"`
	Canceled       bool          `json:"canceled"`
	Truncated      bool          `json:"truncated"`
	Enforcement    string        `json:"enforcement,omitempty"`
	SourceCoverage string        `json:"source_coverage,omitempty"`
}
