// Package implementation records native Codex work and coordinates read-only
// Claude review. It never executes native edits or checks itself.
package implementation

import (
	"context"
	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
	"time"
)

type Reviewer interface {
	Run(context.Context, runner.Request) (runner.Result, error)
}
type PlanReader interface {
	ImplementationContract(context.Context, string) (planning.Contract, error)
	ValidateImplementationContract(context.Context, planning.Contract) error
}
type CheckSpec struct {
	ID            string   `json:"id"`
	Requirements  []string `json:"requirements"`
	PlanReference string   `json:"plan_reference"`
	Required      bool     `json:"required"`
	Argv          []string `json:"argv,omitempty"`
	CWD           string   `json:"cwd,omitempty"`
	Method        string   `json:"method,omitempty"`
	Assumptions   string   `json:"assumptions"`
	InputScope    string   `json:"input_scope"` // source, files, unavailable
	InputFiles    []string `json:"input_files,omitempty"`
}
type BeginInput struct {
	RequirementsID  string      `json:"requirements_id"`
	PlanID          string      `json:"plan_id"`
	InputHash       string      `json:"input_hash"`
	RequestID       string      `json:"request_id"`
	UserInstruction string      `json:"user_instruction"`
	Checks          []CheckSpec `json:"checks"`
}
type IntentInput struct {
	ID               string            `json:"id"`
	ExpectedRevision int64             `json:"expected_revision"`
	RequestID        string            `json:"request_id"`
	Owner            string            `json:"owner"`
	Kind             string            `json:"kind"` // edit, check, repair_cycle
	SourceHash       string            `json:"source_hash"`
	ExpectedFiles    map[string]string `json:"expected_files"` // manifest value or absent
	CheckID          string            `json:"check_id,omitempty"`
	CycleID          string            `json:"cycle_id,omitempty"`
	Rationale        string            `json:"rationale"`
}
type RecordInput struct {
	ID                 string            `json:"id"`
	ExpectedRevision   int64             `json:"expected_revision"`
	RequestID          string            `json:"request_id"`
	Owner              string            `json:"owner"`
	OperationID        string            `json:"operation_id"`
	Status             string            `json:"status"`
	ExpectedFiles      map[string]string `json:"expected_files"`
	ToolReference      string            `json:"tool_reference"`
	Argv               []string          `json:"argv,omitempty"`
	CWD                string            `json:"cwd,omitempty"`
	Method             string            `json:"method,omitempty"`
	Output             string            `json:"output"`
	ExitCode           *int              `json:"exit_code,omitempty"`
	DurationMS         int64             `json:"duration_ms"`
	Assumptions        string            `json:"assumptions"`
	NativeCancellation string            `json:"native_cancellation,omitempty"`
}
type Classification struct {
	TransitionID    string `json:"transition_id,omitempty"`
	Path            string `json:"path"`
	Before          string `json:"before"`
	After           string `json:"after"`
	Kind            string `json:"kind"` // user, unrelated, unknown
	Rationale       string `json:"rationale"`
	UserInstruction string `json:"user_instruction,omitempty"`
}
type Response struct {
	FindingID   string `json:"finding_id"`
	Disposition string `json:"disposition"` // fixed, rejected, unresolved
	Rationale   string `json:"rationale"`
	Material    bool   `json:"material"`
}
type Finding struct {
	UpdatedBy string `json:"updated_by,omitempty"`
	ID        string `json:"id"`
	Author    string `json:"author"`
	Summary   string `json:"summary"`
	Evidence  string `json:"evidence"`
	Material  bool   `json:"material"`
	Status    string `json:"status"`
}
type UpdateInput struct {
	ID                  string           `json:"id"`
	ExpectedRevision    int64            `json:"expected_revision"`
	RequestID           string           `json:"request_id"`
	Classifications     []Classification `json:"classifications"`
	ScopeReason         string           `json:"scope_reason"`
	AdditionalChecks    []CheckSpec      `json:"additional_checks,omitempty"`
	Responses           []Response       `json:"responses"`
	CodexFindings       []Finding        `json:"codex_findings,omitempty"`
	Limitations         []string         `json:"limitations,omitempty"`
	BlockingLimitations []string         `json:"blocking_limitations,omitempty"`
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
type RebindInput struct {
	ID               string      `json:"id"`
	ExpectedRevision int64       `json:"expected_revision"`
	RequestID        string      `json:"request_id"`
	PlanID           string      `json:"plan_id"`
	InputHash        string      `json:"input_hash"`
	RequirementsID   string      `json:"requirements_id"`
	UserInstruction  string      `json:"user_instruction"`
	Checks           []CheckSpec `json:"checks"`
}
type ContinueInput struct {
	ID                 string `json:"id"`
	ExpectedRevision   int64  `json:"expected_revision"`
	RequestID          string `json:"request_id"`
	UserInstruction    string `json:"user_instruction"`
	AdditionalAttempts int    `json:"additional_attempts,omitempty"`
	AdditionalRepairs  int    `json:"additional_repairs,omitempty"`
	Owner              string `json:"owner,omitempty"`
	NativeWorkStopped  bool   `json:"native_work_stopped,omitempty"`
}
type Operation struct {
	Author        string             `json:"author,omitempty"`
	ContractHash  string             `json:"contract_hash"`
	ID            string             `json:"id"`
	Kind          string             `json:"kind"`
	Owner         string             `json:"owner"`
	Status        string             `json:"status"`
	CheckID       string             `json:"check_id,omitempty"`
	CycleID       string             `json:"cycle_id,omitempty"`
	Before        workspace.Snapshot `json:"before"`
	After         workspace.Snapshot `json:"after"`
	ExpectedFiles map[string]string  `json:"expected_files"`
	RecordedFiles map[string]string  `json:"recorded_files,omitempty"`
	ChangedPaths  []string           `json:"changed_paths,omitempty"`
	Rationale     string             `json:"rationale"`
	Evidence      *RecordInput       `json:"evidence,omitempty"`
	InputBefore   map[string]string  `json:"input_before,omitempty"`
	InputAfter    map[string]string  `json:"input_after,omitempty"`
	InputError    string             `json:"input_error,omitempty"`
	StartedAt     time.Time          `json:"started_at"`
	FinishedAt    time.Time          `json:"finished_at,omitempty"`
}
type Cycle struct {
	ID         string    `json:"id"`
	Owner      string    `json:"owner"`
	Status     string    `json:"status"`
	Checks     []string  `json:"checks"`
	StartedAt  time.Time `json:"started_at"`
	FinishedAt time.Time `json:"finished_at,omitempty"`
}
type Coverage struct {
	TransitionID    string `json:"transition_id"`
	Path            string `json:"path"`
	Before          string `json:"before"`
	After           string `json:"after"`
	Kind            string `json:"kind"`
	OperationID     string `json:"operation_id,omitempty"`
	Rationale       string `json:"rationale"`
	UserInstruction string `json:"user_instruction,omitempty"`
}
type Observation struct {
	Snapshot     workspace.Snapshot `json:"snapshot"`
	PreviousHash string             `json:"previous_hash"`
	Coverage     []Coverage         `json:"coverage"`
	OperationID  string             `json:"operation_id,omitempty"`
	At           time.Time          `json:"at"`
}
type Candidate struct {
	Author              string             `json:"author,omitempty"`
	CheckApplicability  map[string]string  `json:"check_applicability"`
	ContractHash        string             `json:"contract_hash"`
	EvidenceHash        string             `json:"evidence_hash"`
	Number              int                `json:"number"`
	Snapshot            workspace.Snapshot `json:"snapshot"`
	Bundle              workspace.Snapshot `json:"bundle"`
	InputHash           string             `json:"input_hash"`
	Diff                string             `json:"diff"`                // Inlined for small candidates and legacy records.
	DiffFile            string             `json:"diff_file,omitempty"` // Complete diff within the sealed bundle.
	Coverage            []Coverage         `json:"coverage"`
	CoverageHash        string             `json:"coverage_hash"`
	CheckIDs            []string           `json:"check_ids"`
	Checks              []CheckSpec        `json:"checks"`
	Responses           []Response         `json:"responses"`
	Findings            []Finding          `json:"findings"`
	Limitations         []string           `json:"limitations"`
	BlockingLimitations []string           `json:"blocking_limitations,omitempty"`
	ScopeReason         string             `json:"scope_reason"`
	Artifact            string             `json:"artifact"`
}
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
	LaunchState string                   `json:"launch_state"`
	Status      string                   `json:"status"`
	StartedAt   time.Time                `json:"started_at"`
	FinishedAt  time.Time                `json:"finished_at,omitempty"`
	Review      *Assessment              `json:"review,omitempty"`
	Artifact    string                   `json:"artifact,omitempty"`
	Error       string                   `json:"error,omitempty"`
	Run         *requirements.Provenance `json:"run,omitempty"`
}
type Grant struct {
	RequestID       string    `json:"request_id"`
	UserInstruction string    `json:"user_instruction"`
	Reviews         int       `json:"reviews"`
	Repairs         int       `json:"repairs"`
	At              time.Time `json:"at"`
}
type Command struct {
	Operation string `json:"operation"`
	RequestID string `json:"request_id"`
	Hash      string `json:"hash"`
}
type ContractEpoch struct {
	Contract        planning.Contract `json:"contract"`
	UserInstruction string            `json:"user_instruction"`
	Checks          []CheckSpec       `json:"checks"`
	At              time.Time         `json:"at"`
}
type Record struct {
	OriginHost string `json:"origin_host,omitempty"`
	// Consumed in the accepting save; never serialized into the formal record.
	cancelAdvisories    string
	ID                  string             `json:"id"`
	Revision            int64              `json:"revision"`
	RequirementsRoot    string             `json:"requirements_root"`
	RepositoryPath      string             `json:"repository_path"`
	CreatedAt           time.Time          `json:"created_at"`
	UpdatedAt           time.Time          `json:"updated_at"`
	Status              string             `json:"status"`
	Control             string             `json:"control"`
	Contract            planning.Contract  `json:"contract"`
	Epochs              []ContractEpoch    `json:"epochs"`
	UserInstruction     string             `json:"user_instruction"`
	Baseline            workspace.Snapshot `json:"baseline"`
	Observations        []Observation      `json:"observations"`
	Operations          []Operation        `json:"operations"`
	Cycles              []Cycle            `json:"cycles"`
	Checks              []CheckSpec        `json:"checks"`
	Candidates          []Candidate        `json:"candidates"`
	Findings            []Finding          `json:"findings"`
	Responses           []Response         `json:"responses"`
	Attempts            []Attempt          `json:"attempts"`
	Allowance           int                `json:"allowance"`
	Used                int                `json:"used"`
	Uncertain           int                `json:"uncertain"`
	RepairLimit         int                `json:"repair_limit"`
	FailedCycles        int                `json:"failed_cycles"`
	FailureEpisode      bool               `json:"failure_episode"`
	PrerequisiteBlocked string             `json:"prerequisite_blocked,omitempty"`
	RetryAllowed        bool               `json:"retry_allowed"`
	Grants              []Grant            `json:"grants"`
	Commands            []Command          `json:"commands"`
	SkillHash           string             `json:"skill_hash"`
	SkillArtifact       string             `json:"skill_artifact"`
	Blockers            []string           `json:"blockers"`
	Error               string             `json:"error,omitempty"`
	EndorsedBy          string             `json:"endorsed_by,omitempty"`
	CodexEndorsed       string             `json:"codex_endorsed,omitempty"`
	Summary             string             `json:"summary,omitempty"`
	FinalArtifact       string             `json:"final_artifact,omitempty"`
	NextAction          string             `json:"next_action"`
}
