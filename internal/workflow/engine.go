package workflow

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"developeragent/internal/model"
	"developeragent/internal/store"
	"developeragent/internal/tickets"
	"developeragent/internal/workspace"
)

type AgentRequest struct {
	Provider, Role, CWD, Prompt string
	Settings                    model.Settings
}
type AgentResult struct {
	Completed                       bool
	Output, Stdout, Stderr, Version string
	ExitCode                        int
	Duration                        time.Duration
}
type Agent interface {
	Run(context.Context, AgentRequest) (AgentResult, error)
}
type CheckRunner func(context.Context, string, model.Command, model.Settings) (model.Check, error)
type Engine struct {
	Store         *store.Store
	Workspaces    *workspace.Manager
	Agent         Agent
	CheckRunner   CheckRunner
	Probe         func(context.Context, model.Settings) []model.Capability
	NativePrepare func(context.Context, string, string, string, string, string) (model.NativeSession, error)
	NativeUpdate  func(context.Context, string, string, string) error
	DataDir       string
	Simulated     bool
	mu            sync.Mutex
	workerMu      sync.Mutex
	cancel        map[string]context.CancelFunc
	wg            sync.WaitGroup
}

func New(s *store.Store, dataDir string) *Engine {
	return &Engine{Store: s, DataDir: dataDir, Workspaces: workspace.New(filepath.Join(dataDir, "workspaces")), cancel: map[string]context.CancelFunc{}}
}
func newID(prefix string) string {
	b := make([]byte, 10)
	_, _ = rand.Read(b)
	return prefix + hex.EncodeToString(b)
}
func (e *Engine) ListTasks() ([]model.Task, error)              { return e.Store.Tasks() }
func (e *Engine) GetTask(id string) (model.TaskDetail, error)   { return e.Store.Detail(id) }
func (e *Engine) ListRepositories() ([]model.Repository, error) { return e.Store.Repositories() }
func (e *Engine) Settings() (model.Settings, error)             { return e.Store.Settings() }
func (e *Engine) Capabilities(ctx context.Context) []model.Capability {
	v, err := e.Settings()
	if err != nil {
		return []model.Capability{{Detail: err.Error()}}
	}
	if e.Probe == nil {
		return []model.Capability{{Provider: "fixture", Available: e.Simulated, Detail: "Deterministic simulated agents; no provider calls"}}
	}
	return e.Probe(ctx, v)
}
func (e *Engine) Configure(v model.Settings) error {
	if v.Concurrency != 1 {
		return errors.New("v1 supports one active task; separate worktrees are used for each task")
	}
	if v.MaxRounds < 1 || v.MaxRounds > 10 || v.TimeoutSeconds < 10 || v.TimeoutSeconds > 7200 || v.MaxOutputBytes < 4096 || v.MaxOutputBytes > 8<<20 || v.RetentionDays < 1 || v.RetentionDays > 3650 {
		return errors.New("settings limits out of range")
	}
	if !idPattern.MatchString(v.GitLabTokenEnv) || strings.ContainsAny(v.CodexPath+v.ClaudePath, "\x00\r\n") {
		return errors.New("invalid executable path or token environment variable")
	}
	if _, err := tickets.New(v.GitLabURL, ""); err != nil {
		return err
	}
	return e.Store.Configure(v)
}
func (e *Engine) AddRepository(r model.Repository) (model.Repository, error) {
	if strings.TrimSpace(r.Name) == "" {
		return r, errors.New("repository name is required")
	}
	r.Path = filepath.Clean(r.Path)
	if !filepath.IsAbs(r.Path) {
		return r, errors.New("repository path must be absolute")
	}
	if r.BaseBranch == "" {
		r.BaseBranch = "main"
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	identity, err := e.Workspaces.Inspect(ctx, r.Path, r.BaseBranch)
	if err != nil {
		return r, err
	}
	if !identity.Clean {
		return r, errors.New("repository contains uncommitted work; commit or use a clean checkout before registration")
	}
	if len(r.Checks) == 0 || len(r.Checks) > 20 {
		return r, errors.New("register between one and twenty trusted verification commands")
	}
	seen := map[string]bool{}
	for _, c := range r.Checks {
		if !idPattern.MatchString(c.Name) || seen[c.Name] || len(c.Argv) == 0 {
			return r, errors.New("checks require unique names and nonempty argv arrays")
		}
		seen[c.Name] = true
		if !oneOf(filepath.Base(c.Argv[0]), "go", "npm", "pnpm", "yarn", "node", "python", "python3", "pytest", "cargo", "rustc", "make", "cmake", "ctest", "dotnet", "php", "composer", "mvn", "gradle", "ruby", "bundle", "rspec", "swift", "swiftlint", "ruff", "uv") {
			return r, fmt.Errorf("check executable %q is not in the supported allowlist", c.Argv[0])
		}
		for _, a := range c.Argv {
			if strings.ContainsRune(a, 0) {
				return r, errors.New("NUL in command argument")
			}
		}
	}
	r.ID = newID("repo-")
	err = e.Store.AddRepository(r)
	return r, err
}

const maxSpecificationBytes = 256 << 10

func (e *Engine) CreateTask(n model.NewTask) (model.Task, error) {
	if strings.TrimSpace(n.Title) == "" || len(n.Title) > 240 || len(n.Description) > maxSpecificationBytes || len(n.Source) > 2048 {
		return model.Task{}, errors.New("provide a title (up to 240 characters) and a bounded specification")
	}
	if strings.TrimSpace(n.Description) == "" && strings.TrimSpace(n.Source) == "" {
		return model.Task{}, errors.New("paste a specification or supply a GitLab source")
	}
	if !oneOf(n.Implementer, "codex", "claude") {
		return model.Task{}, errors.New("choose Codex or Claude as implementer")
	}
	if _, err := e.Store.Repository(n.RepositoryID); err != nil {
		return model.Task{}, err
	}
	if n.Priority < 0 || n.Priority > 10 {
		return model.Task{}, errors.New("priority must be between 0 and 10")
	}
	t := model.Task{ID: newID("task-"), Title: Redact(n.Title), Description: Redact(n.Description), UserContext: Redact(n.Description), Source: n.Source, RepositoryID: n.RepositoryID, Priority: n.Priority, Implementer: n.Implementer, Reviewer: "claude", State: model.Draft, Reason: "Start a read-only requirements review", Revision: 1, CreatedAt: time.Now().UTC(), UpdatedAt: time.Now().UTC(), Simulated: e.Simulated}
	t.NativeFirst = n.NativeFirst
	if n.Implementer == "claude" {
		t.Reviewer = "codex"
	}
	if t.Source != "" {
		settings, er := e.Settings()
		if er != nil {
			return model.Task{}, er
		}
		repo, er := e.Store.Repository(t.RepositoryID)
		if er != nil {
			return model.Task{}, er
		}
		if _, er = tickets.Resolve(settings.GitLabURL, repo.GitLabProject, t.Source); er != nil {
			return model.Task{}, er
		}
	}
	t.SourceHash = store.Hash(t.Description)
	err := e.Store.Create(t, store.Artifact(t.ID, "ticket", t.Description))
	return t, err
}
func (e *Engine) Act(id string, a model.Action) (model.Task, error) {
	a.Rationale = Redact(a.Rationale)
	e.mu.Lock()
	defer e.mu.Unlock()
	t, err := e.Store.Task(id)
	if err != nil {
		return t, err
	}
	if t.Simulated && !e.Simulated && !oneOf(a.Kind, "complete", "cancel", "draft_questions") {
		return t, errors.New("this is a completed simulation record; create a new real task to use live providers, or rerun the demo in a fresh data directory")
	}
	if oneOf(string(t.State), string(model.Pausing), string(model.NativeControl)) && !oneOf(a.Kind, "native_prepare", "native_return") {
		return t, errors.New("native control is held; close native sessions and return control before changing task records")
	}
	if active(t.State) && !oneOf(a.Kind, "cancel", "native_takeover") {
		return t, errors.New("an execution phase is active; wait for its decision gate or cancel it before changing task records")
	}
	from := t.State
	var d *model.Decision
	var artifacts []model.Artifact
	switch a.Kind {
	case "native_takeover", "native_prepare", "native_return", "native_finish":
		return e.nativeActionLocked(t, a)
	case "analyze":
		if !oneOf(string(t.State), string(model.Draft), string(model.Clarification)) {
			return t, errors.New("requirements review can start only from draft or clarification")
		}
		t.State = model.Intake
		t.Reason = "Queued for read-only intake and requirements review"
	case "answer_questions":
		if err := appendClarificationAnswers(&t, a); err != nil {
			return t, err
		}
		d = &model.Decision{Kind: a.Kind, ArtifactHash: a.Hash, Rationale: "Submitted clarification answers and requested a new requirements review"}
		artifacts = append(artifacts, store.Artifact(t.ID, "ticket", t.Description))
		invalidate(&t)
		t.State = model.Intake
		t.Reason = "Answers saved. Queued for read-only requirements review"
	case "approve_scope":
		if !oneOf(string(t.State), string(model.AwaitingScope), string(model.Clarification)) || t.Requirements == nil || a.Hash != t.RequirementsHash {
			return t, errors.New("scope review is not current; refresh before approving")
		}
		if t.Requirements.Gate == "HOLD" {
			return t, errors.New("requirements are on HOLD; revise the ticket and rerun review before approval")
		}
		if len(a.Decisions) != len(t.Requirements.Items) {
			return t, errors.New("record an explicit include, defer or exclude decision for every requirement")
		}
		scope := model.Scope{Decisions: a.Decisions, Rationale: Redact(a.Rationale), SourceHash: t.SourceHash, ReviewHash: t.RequirementsHash}
		for _, r := range t.Requirements.Items {
			choice := a.Decisions[r.ID]
			if !oneOf(choice, "included", "deferred", "excluded") {
				return t, fmt.Errorf("missing decision for %s", r.ID)
			}
			if choice == "included" {
				if r.Classification == "BLOCKED" || len(r.Acceptance) == 0 {
					return t, fmt.Errorf("%s remains blocked or has no acceptance criteria", r.ID)
				}
				scope.Requirements = append(scope.Requirements, r)
			}
			if (choice != "included" || r.Classification != "READY") && strings.TrimSpace(a.Rationale) == "" {
				return t, errors.New("exclusions, deferrals and unresolved questions require a human rationale")
			}
		}
		if len(scope.Requirements) == 0 {
			return t, errors.New("include at least one requirement")
		}
		resetExecution(&t)
		t.Scope = &scope
		t.ScopeHash = store.Hash(scope)
		t.Plan = nil
		t.PlanHash = ""
		t.ApprovedPlanHash = ""
		t.State = model.Planning
		t.Reason = "Scope approved; generating a read-only implementation plan"
		artifacts = append(artifacts, store.Artifact(t.ID, "approved_scope", scope))
		d = &model.Decision{Kind: "scope", ArtifactHash: t.ScopeHash, Rationale: a.Rationale}
	case "approve_plan":
		if t.State != model.AwaitingPlan || t.Plan == nil || a.Hash != t.PlanHash || t.Plan.ScopeHash != t.ScopeHash {
			return t, errors.New("plan is missing or stale; refresh before approving")
		}
		if len(t.Plan.OpenDecisions) > 0 {
			return t, errors.New("plan has unresolved decisions; request changes before approval")
		}
		r, er := e.Store.Repository(t.RepositoryID)
		if er != nil {
			return t, er
		}
		if len(r.Checks) == 0 {
			return t, errors.New("configure at least one verification command before implementation")
		}
		t.ApprovedPlanHash = t.PlanHash
		t.State = model.Queued
		t.Reason = "Scope and plan approved; queued for isolated implementation"
		d = &model.Decision{Kind: "plan", ArtifactHash: t.PlanHash, Rationale: a.Rationale}
	case "request_changes":
		if active(t.State) {
			return t, errors.New("cancel active execution before changing scope")
		}
		if strings.TrimSpace(a.Text) == "" || len(a.Text) > maxSpecificationBytes {
			return t, errors.New("provide the complete revised specification")
		}
		t.Description = Redact(a.Text)
		t.UserContext = t.Description
		t.SourceHash = store.Hash(t.Description)
		invalidate(&t)
		t.State = model.Draft
		t.Reason = "Specification revised; previous approvals invalidated"
		artifacts = append(artifacts, store.Artifact(t.ID, "ticket", t.Description))
		d = &model.Decision{Kind: "revise_scope", ArtifactHash: t.SourceHash, Rationale: a.Rationale}
	case "cancel":
		if oneOf(string(t.State), string(model.Completed), string(model.Canceled)) {
			return t, errors.New("task already finished")
		}
		if cancel := e.cancel[id]; cancel != nil {
			cancel()
		}
		t.ResumeState = t.State
		t.State = model.Canceled
		t.Reason = "Canceled by human; worktree and evidence retained"
	case "retry":
		if e.cancel[id] != nil {
			return t, errors.New("the previous process is still stopping; wait for its final execution record before retrying")
		}
		if !oneOf(string(t.State), string(model.Failed), string(model.Blocked), string(model.Canceled)) {
			return t, errors.New("only failed, blocked or canceled runs can be retried")
		}
		if !active(t.ResumeState) {
			t.ResumeState = model.Intake
		}
		t.State = t.ResumeState
		t.Reason = "Human requested retry; approvals and repository state will be revalidated"
		d = &model.Decision{Kind: "retry", ArtifactHash: t.SnapshotHash, Rationale: a.Rationale}
	case "complete":
		if t.State != model.Ready {
			return t, errors.New("task is not ready for human review")
		}
		repo, er := e.Store.Repository(t.RepositoryID)
		if er != nil {
			return t, er
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if er = e.preflight(ctx, t, repo, true); er != nil {
			return t, er
		}
		if t.Native != nil {
			if er = e.checkNativeIdentity(ctx, t); er != nil {
				return t, er
			}
		}
		approvedSnapshot := t.SnapshotHash
		if er = e.capture(ctx, &t); er != nil {
			return t, er
		}
		if t.SnapshotHash != approvedSnapshot {
			return t, errors.New("worktree changed after final verification; renew review before accepting")
		}
		if err = releaseGate(t); err != nil {
			return t, err
		}
		t.State = model.Completed
		t.Reason = "Human accepted final handoff; no branch was pushed or merged"
		d = &model.Decision{Kind: "complete", ArtifactHash: t.SnapshotHash, Rationale: a.Rationale}
	case "draft_questions":
		if t.Requirements == nil {
			return t, errors.New("complete requirements analysis first")
		}
		t.DraftComment = t.Requirements.Questions
		if t.DraftComment == "" {
			t.DraftComment = "No clarification questions needed."
		}
		t.CommentHash = store.Hash(t.DraftComment)
		t.Reason = "Clarification draft prepared; posting requires a separate human action"
		artifacts = append(artifacts, store.Artifact(t.ID, "comment_draft", t.DraftComment))
	case "post_comment":
		if a.Hash == "" || a.Hash != t.CommentHash || t.DraftComment == "" {
			return t, errors.New("comment preview changed; review it again")
		}
		s, er := e.Settings()
		if er != nil {
			return t, er
		}
		if !s.AllowGitLabPost {
			return t, errors.New("GitLab posting is disabled in settings")
		}
		if os.Getenv(s.GitLabTokenEnv) == "" {
			return t, errors.New("configure the GitLab token environment variable before posting")
		}
		if t.Source == "" {
			return t, errors.New("task has no GitLab source")
		}
		r, er := e.Store.Repository(t.RepositoryID)
		if er != nil {
			return t, er
		}
		client, er := tickets.New(s.GitLabURL, os.Getenv(s.GitLabTokenEnv))
		if er != nil {
			return t, er
		}
		op := store.Hash([]string{t.ID, t.Source, t.CommentHash})
		if er = e.Store.BeginOperation(op, t.ID); er != nil {
			return t, er
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		url, er := client.PostComment(ctx, r.GitLabProject, t.Source, t.DraftComment)
		if er != nil {
			_ = e.Store.EndOperation(op, "uncertain", Redact(er.Error()))
			return t, fmt.Errorf("comment result must be reconciled in GitLab before retry: %w", er)
		}
		_ = e.Store.EndOperation(op, "succeeded", url)
		t.CommentURL = url
		t.Reason = "Human-approved clarification comment posted"
		d = &model.Decision{Kind: "post_comment", ArtifactHash: t.CommentHash, Rationale: a.Rationale}
	case "refresh_ticket":
		if active(t.State) {
			return t, errors.New("cancel active execution before refreshing ticket")
		}
		if t.Source == "" {
			return t, errors.New("task has no GitLab source")
		}
		t.State = model.Intake
		t.Reason = "Checking source revision; changed content invalidates prior approvals"
	default:
		return t, errors.New("unknown action")
	}
	err = e.Store.Save(&t, from, "human", t.Reason, d, artifacts...)
	return t, err
}

func appendClarificationAnswers(t *model.Task, a model.Action) error {
	if t.State != model.Clarification || t.Requirements == nil || t.Requirements.Gate != "HOLD" ||
		a.Hash == "" || a.Hash != t.RequirementsHash || a.Revision != t.Revision {
		return errors.New("these questions have changed; refresh the requirements before answering")
	}
	questions := t.Requirements.ClarificationPrompts()
	if len(a.Answers) != len(questions) {
		return errors.New("submitted answers do not match this review's questions")
	}
	var pairs strings.Builder
	for i, answer := range a.Answers {
		answer = strings.TrimSpace(answer)
		if answer == "" {
			continue
		}
		if pairs.Len()+len(questions[i])+len(answer) > maxSpecificationBytes {
			return errors.New("clarification answers exceed the specification size limit")
		}
		fmt.Fprintf(&pairs, "\n\nQuestion: %s\nAnswer: %s", Redact(questions[i]), Redact(answer))
	}
	if pairs.Len() == 0 {
		return errors.New("enter at least one answer before submitting")
	}
	block := "Clarification answers" + pairs.String()
	updatedSpec := t.Description + "\n\n" + block
	updatedContext := updatedSpec
	if t.Source != "" {
		// Intake fetches the remote ticket again and combines it with UserContext.
		// Keep only the human-provided context here, including prior answers.
		updatedContext = block
		if t.UserContext != "" {
			updatedContext = t.UserContext + "\n\n" + block
		} else {
			updatedSpec = ticketWithContext(t.Description, updatedContext)
		}
	}
	if len(updatedContext) > maxSpecificationBytes {
		return errors.New("the specification and answers exceed the 256 KiB limit")
	}
	t.Description = updatedSpec
	t.UserContext = updatedContext
	t.SourceHash = store.Hash(updatedSpec)
	return nil
}

func resetExecution(t *model.Task) {
	t.Native = nil
	t.MRDraft = ""
	t.Worktree = ""
	t.Branch = ""
	t.SnapshotHash = ""
	t.Diff = ""
	t.ChangedFiles = nil
	t.Reviews = nil
	t.Fixes = nil
	t.Checks = nil
	t.Verification = nil
}
func invalidate(t *model.Task) {
	resetExecution(t)
	t.Requirements = nil
	t.RequirementsHash = ""
	t.Scope = nil
	t.ScopeHash = ""
	t.Plan = nil
	t.PlanHash = ""
	t.ApprovedPlanHash = ""
	t.DraftComment = ""
	t.CommentHash = ""
	t.CommentURL = ""
}

func (e *Engine) Recover() error {
	ts, err := e.ListTasks()
	if err != nil {
		return err
	}
	for _, t := range ts {
		if t.State == model.Pausing {
			e.mu.Lock()
			e.finishNativePauseLocked(t.ID)
			e.mu.Unlock()
			continue
		}
		if active(t.State) && t.State != model.Queued {
			from := t.State
			t.ResumeState = from
			t.State = model.Blocked
			t.Reason = "Process interrupted by restart. Inspect retained worktree and logs, then explicitly retry."
			if err = e.Store.Save(&t, from, "system", t.Reason, nil); err != nil {
				return err
			}
		}
	}
	return nil
}
func (e *Engine) Start(ctx context.Context) {
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		ticker := time.NewTicker(300 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				e.Tick(ctx)
			}
		}
	}()
}
func (e *Engine) Wait() { e.wg.Wait() }

// Tick executes one durable phase. A single worker serializes all writers;
// cancellation remains available while model subprocesses are running.
func (e *Engine) Tick(ctx context.Context) {
	if !e.workerMu.TryLock() {
		return
	}
	defer e.workerMu.Unlock()
	ts, err := e.ListTasks()
	if err != nil {
		return
	}
	sort.SliceStable(ts, func(i, j int) bool { return ts[i].Priority > ts[j].Priority })
	for _, t := range ts {
		if t.Simulated && !e.Simulated {
			continue
		}
		if !active(t.State) {
			continue
		}
		runCtx, cancel := context.WithCancel(ctx)
		e.mu.Lock()
		current, readErr := e.Store.Task(t.ID)
		if readErr != nil || current.Revision != t.Revision {
			e.mu.Unlock()
			cancel()
			return
		}
		e.cancel[t.ID] = cancel
		e.mu.Unlock()
		err = e.step(runCtx, &t)
		cancel()
		e.mu.Lock()
		delete(e.cancel, t.ID)
		e.finishNativePauseLocked(t.ID)
		e.mu.Unlock()
		if err != nil && !errors.Is(err, store.ErrConflict) {
			e.mu.Lock()
			latest, er := e.Store.Task(t.ID)
			if er == nil && active(latest.State) {
				from := latest.State
				latest.ResumeState = from
				latest.State = model.Blocked
				latest.Reason = Redact(err.Error())
				_ = e.Store.Save(&latest, from, "system", latest.Reason, nil)
			}
			e.mu.Unlock()
		}
		return
	}
}
func (e *Engine) transition(t *model.Task, to model.State, reason string, artifacts ...model.Artifact) error {
	from := t.State
	t.State = to
	t.Reason = reason
	return e.persist(t, from, "workflow", reason, nil, artifacts...)
}

// Worker persistence serializes with human actions. Cancellation therefore
// records its intent against the latest phase without losing a CAS race.
func (e *Engine) persist(t *model.Task, from model.State, actor, message string, d *model.Decision, artifacts ...model.Artifact) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Store.Save(t, from, actor, message, d, artifacts...)
}
