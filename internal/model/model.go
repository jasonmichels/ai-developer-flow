package model

import "time"

type State string

const (
	Draft              State = "DRAFT"
	Intake             State = "INTAKE"
	RequirementsReview State = "REQUIREMENTS_REVIEW"
	AwaitingScope      State = "AWAITING_SCOPE_APPROVAL"
	Planning           State = "PLANNING"
	AwaitingPlan       State = "AWAITING_PLAN_APPROVAL"
	Queued             State = "QUEUED"
	Implementing       State = "IMPLEMENTING"
	Testing            State = "TESTING"
	PeerReview         State = "PEER_REVIEW"
	Rework             State = "REWORK"
	Verifying          State = "VERIFYING"
	Ready              State = "READY_FOR_HUMAN_REVIEW"
	Completed          State = "COMPLETED"
	Clarification      State = "AWAITING_CLARIFICATION"
	Blocked            State = "BLOCKED"
	Failed             State = "FAILED"
	Canceled           State = "CANCELED"
	Escalated          State = "ESCALATED"
	Pausing            State = "PAUSING"
	NativeControl      State = "NATIVE_CONTROL"
)

type Command struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
}

type Repository struct {
	ID            string    `json:"id"`
	Name          string    `json:"name"`
	Path          string    `json:"path"`
	BaseBranch    string    `json:"base_branch"`
	GitLabProject string    `json:"gitlab_project"`
	Checks        []Command `json:"checks"`
}

type Requirement struct {
	ID             string   `json:"id"`
	Text           string   `json:"text"`
	Source         string   `json:"source"`
	Evidence       string   `json:"evidence"`
	Classification string   `json:"classification"`
	Impact         string   `json:"impact"`
	Reason         string   `json:"reason"`
	Acceptance     []string `json:"acceptance"`
}

type Requirements struct {
	Gate              string        `json:"gate"`
	Outcome           string        `json:"outcome"`
	Items             []Requirement `json:"items"`
	Simplifications   []string      `json:"simplifications"`
	Questions         string        `json:"questions"`
	BlockingQuestions []string      `json:"blocking_questions,omitempty"`
	Markdown          string        `json:"markdown"`
}

type Scope struct {
	Requirements []Requirement     `json:"requirements"`
	Decisions    map[string]string `json:"decisions"`
	Rationale    string            `json:"rationale"`
	SourceHash   string            `json:"source_hash"`
	ReviewHash   string            `json:"review_hash"`
}

type AcceptanceMapping struct {
	RequirementID string   `json:"requirement_id"`
	CheckNames    []string `json:"check_names"`
	Method        string   `json:"method"`
}

type Plan struct {
	Summary       string              `json:"summary"`
	Markdown      string              `json:"markdown"`
	Files         []string            `json:"files"`
	Risks         []string            `json:"risks"`
	OpenDecisions []string            `json:"open_decisions"`
	Acceptance    []AcceptanceMapping `json:"acceptance"`
	ScopeHash     string              `json:"scope_hash"`
}

type Finding struct {
	ID       string `json:"id"`
	Severity string `json:"severity"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Title    string `json:"title"`
	Evidence string `json:"evidence"`
	Impact   string `json:"impact"`
	Remedy   string `json:"remedy"`
	Status   string `json:"status"`
	Response string `json:"response"`
}

type Review struct {
	Round        int       `json:"round"`
	Reviewer     string    `json:"reviewer"`
	Summary      string    `json:"summary"`
	Findings     []Finding `json:"findings"`
	ScopeDrift   []string  `json:"scope_drift"`
	ArtifactHash string    `json:"artifact_hash"`
	SnapshotHash string    `json:"snapshot_hash"`
}

type FixResponse struct {
	Summary   string    `json:"summary"`
	Responses []Finding `json:"responses"`
}

type Check struct {
	Name         string    `json:"name"`
	Argv         []string  `json:"argv"`
	ExitCode     int       `json:"exit_code"`
	Stdout       string    `json:"stdout"`
	Stderr       string    `json:"stderr"`
	StartedAt    time.Time `json:"started_at"`
	DurationMS   int64     `json:"duration_ms"`
	SnapshotHash string    `json:"snapshot_hash"`
}

type Criterion struct {
	RequirementID string   `json:"requirement_id"`
	Status        string   `json:"status"`
	Evidence      string   `json:"evidence"`
	CheckNames    []string `json:"check_names"`
}

type Verification struct {
	SnapshotHash   string      `json:"snapshot_hash"`
	Recommendation string      `json:"recommendation"`
	Summary        string      `json:"summary"`
	Criteria       []Criterion `json:"criteria"`
	ScopeDrift     []string    `json:"scope_drift"`
	Risks          []string    `json:"risks"`
}

type Run struct {
	Completed    bool      `json:"completed"`
	ID           string    `json:"id"`
	Provider     string    `json:"provider"`
	Role         string    `json:"role"`
	Version      string    `json:"version"`
	StartedAt    time.Time `json:"started_at"`
	DurationMS   int64     `json:"duration_ms"`
	ExitCode     int       `json:"exit_code"`
	ArtifactHash string    `json:"artifact_hash"`
	Error        string    `json:"error"`
}

// NativeSession identifies a persistent conversation in a native provider app.
// It is separate from the isolated, disposable automated execution sessions.
type NativeSession struct {
	SessionID     string `json:"session_id"`
	OpenURL       string `json:"open_url"`
	StartCommand  string `json:"start_command"`
	ResumeCommand string `json:"resume_command"`
}

type NativeHandoff struct {
	ID               string    `json:"id"`
	Provider         string    `json:"provider"`
	SessionID        string    `json:"session_id"`
	ContextPath      string    `json:"context_path"`
	CWD              string    `json:"cwd"`
	OpenURL          string    `json:"open_url"`
	StartCommand     string    `json:"start_command"`
	ResumeCommand    string    `json:"resume_command"`
	Prompt           string    `json:"prompt"`
	OriginalState    State     `json:"original_state"`
	BaselineHash     string    `json:"baseline_hash"`
	ScopeHash        string    `json:"scope_hash"`
	PlanHash         string    `json:"plan_hash"`
	GitMetadataHash  string    `json:"git_metadata_hash"`
	WorktreeIdentity string    `json:"worktree_identity"`
	StartedAt        time.Time `json:"started_at"`
	ReturnedAt       time.Time `json:"returned_at"`
	ReturnNote       string    `json:"return_note"`
	FinalPreparedAt  time.Time `json:"final_prepared_at"`
}

type Task struct {
	ID               string         `json:"id"`
	Revision         int            `json:"revision"`
	Title            string         `json:"title"`
	Source           string         `json:"source"`
	SourceVersion    string         `json:"source_version"`
	UserContext      string         `json:"user_context"`
	Description      string         `json:"description"`
	RepositoryID     string         `json:"repository_id"`
	Priority         int            `json:"priority"`
	Implementer      string         `json:"implementer"`
	Reviewer         string         `json:"reviewer"`
	State            State          `json:"state"`
	Reason           string         `json:"reason"`
	ResumeState      State          `json:"resume_state"`
	CreatedAt        time.Time      `json:"created_at"`
	UpdatedAt        time.Time      `json:"updated_at"`
	BaseSHA          string         `json:"base_sha"`
	Worktree         string         `json:"worktree"`
	Branch           string         `json:"branch"`
	SourceHash       string         `json:"source_hash"`
	RequirementsHash string         `json:"requirements_hash"`
	ScopeHash        string         `json:"scope_hash"`
	PlanHash         string         `json:"plan_hash"`
	ApprovedPlanHash string         `json:"approved_plan_hash"`
	SnapshotHash     string         `json:"snapshot_hash"`
	Requirements     *Requirements  `json:"requirements,omitempty"`
	Scope            *Scope         `json:"scope,omitempty"`
	Plan             *Plan          `json:"plan,omitempty"`
	Reviews          []Review       `json:"reviews"`
	Fixes            []FixResponse  `json:"fixes"`
	Checks           []Check        `json:"checks"`
	Runs             []Run          `json:"runs"`
	Verification     *Verification  `json:"verification,omitempty"`
	MRDraft          string         `json:"mr_draft"`
	Diff             string         `json:"diff"`
	ChangedFiles     []string       `json:"changed_files"`
	DraftComment     string         `json:"draft_comment"`
	CommentHash      string         `json:"comment_hash"`
	CommentURL       string         `json:"comment_url"`
	Simulated        bool           `json:"simulated"`
	NativeFirst      bool           `json:"native_first"`
	Native           *NativeHandoff `json:"native,omitempty"`
}

type Event struct {
	ID      int64     `json:"id"`
	TaskID  string    `json:"task_id"`
	At      time.Time `json:"at"`
	Actor   string    `json:"actor"`
	From    State     `json:"from"`
	To      State     `json:"to"`
	Message string    `json:"message"`
}

type Decision struct {
	ID           int64     `json:"id"`
	TaskID       string    `json:"task_id"`
	Kind         string    `json:"kind"`
	ArtifactHash string    `json:"artifact_hash"`
	Actor        string    `json:"actor"`
	Rationale    string    `json:"rationale"`
	At           time.Time `json:"at"`
}

type Artifact struct {
	Hash      string    `json:"hash"`
	TaskID    string    `json:"task_id"`
	Kind      string    `json:"kind"`
	Content   string    `json:"content"`
	CreatedAt time.Time `json:"created_at"`
}

type TaskDetail struct {
	Task       Task       `json:"task"`
	Repository Repository `json:"repository"`
	Events     []Event    `json:"events"`
	Decisions  []Decision `json:"decisions"`
	Artifacts  []Artifact `json:"artifacts"`
}

type NewTask struct {
	NativeFirst  bool   `json:"native_first"`
	Title        string `json:"title"`
	Source       string `json:"source"`
	Description  string `json:"description"`
	RepositoryID string `json:"repository_id"`
	Implementer  string `json:"implementer"`
	Priority     int    `json:"priority"`
}

type Action struct {
	Answers   []string          `json:"answers,omitempty"`
	Revision  int               `json:"revision,omitempty"`
	Provider  string            `json:"provider"`
	Kind      string            `json:"kind"`
	Hash      string            `json:"hash"`
	Rationale string            `json:"rationale"`
	Text      string            `json:"text"`
	Decisions map[string]string `json:"decisions"`
}

type Settings struct {
	CodexPath       string `json:"codex_path"`
	ClaudePath      string `json:"claude_path"`
	MaxRounds       int    `json:"max_rounds"`
	TimeoutSeconds  int    `json:"timeout_seconds"`
	MaxOutputBytes  int    `json:"max_output_bytes"`
	Concurrency     int    `json:"concurrency"`
	GitLabURL       string `json:"gitlab_url"`
	GitLabTokenEnv  string `json:"gitlab_token_env"`
	AllowGitLabPost bool   `json:"allow_gitlab_post"`
	RetentionDays   int    `json:"retention_days"`
}

type Capability struct {
	Provider  string `json:"provider"`
	Path      string `json:"path"`
	Version   string `json:"version"`
	Available bool   `json:"available"`
	Detail    string `json:"detail"`
}

func DefaultSettings() Settings {
	return Settings{CodexPath: "codex", ClaudePath: "claude", MaxRounds: 3, TimeoutSeconds: 900, MaxOutputBytes: 2 << 20, Concurrency: 1, GitLabURL: "https://gitlab.com", GitLabTokenEnv: "GITLAB_TOKEN", RetentionDays: 30}
}
