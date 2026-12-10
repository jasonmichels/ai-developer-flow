// Package planning coordinates a bounded Claude critique of plans authored in
// the current Codex conversation. It never implements a plan.
package planning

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
type RequirementsReader interface {
	Status(context.Context, string) (requirements.Record, error)
}

type BeginInput struct {
	RequirementsID string `json:"requirements_id"`
	RequestID      string `json:"request_id"`
}
type ChangeReason struct {
	Path      string `json:"path"`
	Rationale string `json:"rationale"`
}
type Response struct {
	FindingID   string `json:"finding_id"`
	Disposition string `json:"disposition"` // incorporated, rejected, unresolved
	Rationale   string `json:"rationale"`
	Material    bool   `json:"material"` // Codex's position, independent of Claude's
}
type UpdateInput struct {
	ID               string         `json:"id"`
	ExpectedRevision int64          `json:"expected_revision"`
	RequestID        string         `json:"request_id"`
	Plan             string         `json:"plan"`
	RequirementsID   string         `json:"requirements_id,omitempty"`
	Responses        []Response     `json:"responses"`
	UnrelatedChanges []ChangeReason `json:"unrelated_changes,omitempty"`
}
type ReviewInput struct {
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
	RequestID        string `json:"request_id"`
}
type ReconcileInput struct {
	ID               string     `json:"id"`
	ExpectedRevision int64      `json:"expected_revision"`
	RequestID        string     `json:"request_id"`
	InputHash        string     `json:"input_hash"`
	Responses        []Response `json:"responses"`
	CodexEndorsed    bool       `json:"codex_endorsed"`
	Summary          string     `json:"summary"`
	UserOverride     string     `json:"user_override,omitempty"`
}
type ContinueInput struct {
	ID                 string `json:"id"`
	ExpectedRevision   int64  `json:"expected_revision"`
	RequestID          string `json:"request_id"`
	UserInstruction    string `json:"user_instruction"`
	AdditionalAttempts int    `json:"additional_attempts,omitempty"`
}

type RequirementRef struct {
	ID           string `json:"id"`
	Revision     int64  `json:"revision"`
	Hash         string `json:"hash"`
	Report       string `json:"report"`
	Context      string `json:"context"`
	SnapshotHash string `json:"snapshot_hash"`
}
type PlanVersion struct {
	Author       string             `json:"author,omitempty"`
	Number       int                `json:"number"`
	Text         string             `json:"text"`
	Hash         string             `json:"hash"`
	InputHash    string             `json:"input_hash"`
	Requirements RequirementRef     `json:"requirements"`
	Snapshot     workspace.Snapshot `json:"snapshot"`
	Responses    []Response         `json:"responses"`
	Artifact     string             `json:"artifact"`
	Findings     []Finding          `json:"findings"`
}
type Finding struct {
	ID       string `json:"id"`
	Summary  string `json:"summary"`
	Evidence string `json:"evidence"`
	Material bool   `json:"material"`
	Status   string `json:"status"` // open or resolved; only explicit Claude resolution closes it
}

// A review must echo the exact input identity. New findings use new:<unique-key>;
// the service assigns stable F-number identities. Prior findings use those IDs.
type Assessment struct {
	InputHash string    `json:"input_hash"`
	Report    string    `json:"report"`
	Endorsed  bool      `json:"endorsed"`
	Findings  []Finding `json:"findings"`
}
type Attempt struct {
	RequestedBy string                   `json:"requested_by,omitempty"`
	Number      int                      `json:"number"`
	RequestID   string                   `json:"request_id"`
	InputHash   string                   `json:"input_hash"`
	PlanVersion int                      `json:"plan_version"`
	LaunchState string                   `json:"launch_state"` // reserved, started, not_started, unknown
	Status      string                   `json:"status"`
	StartedAt   time.Time                `json:"started_at"`
	FinishedAt  time.Time                `json:"finished_at,omitempty"`
	Review      *Assessment              `json:"review,omitempty"`
	Artifact    string                   `json:"artifact,omitempty"`
	Error       string                   `json:"error,omitempty"`
	Run         *requirements.Provenance `json:"run,omitempty"`
}
type Grant struct {
	RequestID          string    `json:"request_id"`
	UserInstruction    string    `json:"user_instruction"`
	AdditionalAttempts int       `json:"additional_attempts"`
	At                 time.Time `json:"at"`
}
type SourceObservation struct {
	Snapshot workspace.Snapshot `json:"snapshot"`
	Reasons  []ChangeReason     `json:"reasons"`
	At       time.Time          `json:"at"`
}
type Command struct {
	Operation string `json:"operation"`
	RequestID string `json:"request_id"`
	Hash      string `json:"hash"`
}
type Record struct {
	OriginHost string `json:"origin_host,omitempty"`
	// Consumed in the accepting save; never serialized into the formal record.
	cancelAdvisories    string
	ID                  string              `json:"id"`
	Revision            int64               `json:"revision"`
	Status              string              `json:"status"`
	RequirementsRoot    string              `json:"requirements_root"`
	RepositoryPath      string              `json:"repository_path,omitempty"`
	CreatedAt           time.Time           `json:"created_at"`
	UpdatedAt           time.Time           `json:"updated_at"`
	Requirements        RequirementRef      `json:"requirements"`
	Snapshot            workspace.Snapshot  `json:"snapshot"`
	SkillHash           string              `json:"skill_hash"`
	SkillArtifact       string              `json:"skill_artifact"`
	Versions            []PlanVersion       `json:"versions"`
	Findings            []Finding           `json:"findings"`
	Responses           []Response          `json:"responses"`
	Attempts            []Attempt           `json:"attempts"`
	Allowance           int                 `json:"allowance"`
	Used                int                 `json:"used"`
	Uncertain           int                 `json:"uncertain"`
	Grants              []Grant             `json:"grants"`
	RetryAllowed        bool                `json:"retry_allowed"`
	Observations        []SourceObservation `json:"observations"`
	Commands            []Command           `json:"commands"`
	EndorsedBy          string              `json:"endorsed_by,omitempty"`
	CodexEndorsed       string              `json:"codex_endorsed,omitempty"`
	Summary             string              `json:"summary,omitempty"`
	FinalArtifact       string              `json:"final_artifact,omitempty"`
	Error               string              `json:"error,omitempty"`
	NextAction          string              `json:"next_action"`
	ContractGeneration  int64               `json:"contract_generation,omitempty"`
	FreshnessReason     string              `json:"freshness_reason,omitempty"`
	FreshnessPaths      []string            `json:"freshness_paths,omitempty"`
	FreshnessSourceHash string              `json:"freshness_source_hash,omitempty"`
	ContractEvents      []ContractEventRef  `json:"contract_events,omitempty"`
	eventOperation      string
}
