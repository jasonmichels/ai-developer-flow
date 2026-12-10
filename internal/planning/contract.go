package planning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"developeragent/internal/workspace"
)

// Contract is an immutable, server-produced proof of an actual agreement. It is
// deliberately not an MCP input schema and never grants implementation itself.
type Contract struct {
	EndorsedBy        string              `json:"endorsed_by,omitempty"`
	PlanID            string              `json:"plan_id"`
	RequirementsRoot  string              `json:"requirements_root"`
	RepositoryPath    string              `json:"repository_path"`
	Requirements      RequirementRef      `json:"requirements"`
	Plan              PlanVersion         `json:"plan"`
	Snapshot          workspace.Snapshot  `json:"snapshot"`
	Generation        int64               `json:"generation"`
	AgreementRevision int64               `json:"agreement_revision"`
	ProofHash         string              `json:"proof_hash"`
	SkillHash         string              `json:"skill_hash"`
	SkillArtifact     string              `json:"skill_artifact"`
	AgreementArtifact string              `json:"agreement_artifact"`
	CodexEndorsed     string              `json:"codex_endorsed"`
	Review            Attempt             `json:"review"`
	Findings          []Finding           `json:"findings"`
	Responses         []Response          `json:"responses"`
	Observations      []SourceObservation `json:"observations"`
	Summary           string              `json:"summary"`
}

type ContractEventRef struct {
	Revision int64  `json:"revision"`
	Hash     string `json:"hash"`
	Artifact string `json:"artifact"`
}

type contractEvent struct {
	Revision        int64    `json:"revision"`
	Operation       string   `json:"operation"`
	RequestID       string   `json:"request_id,omitempty"`
	RequestHash     string   `json:"request_hash,omitempty"`
	OldGeneration   int64    `json:"old_generation"`
	NewGeneration   int64    `json:"new_generation"`
	PreviousHash    string   `json:"previous_hash,omitempty"`
	OldInput        string   `json:"old_input"`
	NewInput        string   `json:"new_input"`
	OldSource       string   `json:"old_source"`
	NewSource       string   `json:"new_source"`
	OldRequirements string   `json:"old_requirements"`
	NewRequirements string   `json:"new_requirements"`
	FreshnessReason string   `json:"freshness_reason,omitempty"`
	ChangedPaths    []string `json:"changed_paths,omitempty"`
	Outcome         string   `json:"outcome"`
	StateHash       string   `json:"state_hash"`
}

func inputOf(r Record) string {
	if p := current(r); p != nil {
		return p.InputHash
	}
	return ""
}

func contractStateHash(r Record) string {
	// Bind the complete authority-bearing state, excluding revision metadata and
	// the event references themselves to avoid a circular hash.
	r.Revision = 0
	r.CreatedAt, r.UpdatedAt = time.Time{}, time.Time{}
	r.ContractEvents = nil
	r.Used, r.Uncertain, r.NextAction = 0, 0, ""
	return hash(r)
}

// recordContractEvent is invoked only by the private transactional state save.
// Callers cannot supply generations or reason codes through the public inputs.
func (s *Service) recordContractEvent(ctx context.Context, r *Record, create bool) error {
	var old Record
	if !create {
		var err error
		old, err = s.load(ctx, r.ID)
		if err != nil {
			return err
		}
		if old.Revision != r.Revision-1 {
			return ErrConflict
		}
	}
	op := r.eventOperation
	if op == "" {
		op = "observation"
	}
	if !create {
		if err := s.verifyContractEvents(ctx, old); err != nil {
			return err
		}
	}
	var command Command
	if len(r.Commands) > len(old.Commands) {
		command = r.Commands[len(r.Commands)-1]
		op = command.Operation
	}
	if strings.HasPrefix(op, "review_") && len(r.Attempts) > 0 {
		last := r.Attempts[len(r.Attempts)-1]
		for _, c := range r.Commands {
			if c.Operation == "review" && c.RequestID == last.RequestID {
				command = c
				break
			}
		}
	}
	advance := false
	switch op {
	case "begin":
	case "update":
		advance = inputOf(*r) != inputOf(old) || r.Requirements.Hash != old.Requirements.Hash || r.RepositoryPath != old.RepositoryPath || len(r.Observations) != len(old.Observations)
	case "continue", "review", "reconcile":
		advance = true
	default:
		if r.Status != old.Status && (r.Status == "canceled" || r.Status == "failed" || r.Status == "interrupted") {
			advance = true
			if op == "observation" {
				op = r.Status
			}
		}
	}
	r.ContractGeneration = old.ContractGeneration
	if advance {
		r.ContractGeneration++
	}
	prev := ""
	if n := len(old.ContractEvents); n > 0 {
		prev = old.ContractEvents[n-1].Hash
	}
	paths := r.FreshnessPaths
	if !create && old.Snapshot.Hash != r.Snapshot.Hash {
		var err error
		paths, err = workspace.ChangedPaths(ctx, old.Snapshot, r.Snapshot)
		if err != nil {
			return err
		}
	}
	oldSource, newSource := old.Snapshot.Hash, r.Snapshot.Hash
	if old.FreshnessSourceHash != "" {
		oldSource = old.FreshnessSourceHash
	}
	if r.FreshnessSourceHash != "" {
		newSource = r.FreshnessSourceHash
	}
	e := contractEvent{Revision: r.Revision, Operation: op, RequestID: command.RequestID, RequestHash: command.Hash, OldGeneration: old.ContractGeneration, NewGeneration: r.ContractGeneration, PreviousHash: prev, OldInput: inputOf(old), NewInput: inputOf(*r), OldSource: oldSource, NewSource: newSource, OldRequirements: old.Requirements.Hash, NewRequirements: r.Requirements.Hash, FreshnessReason: r.FreshnessReason, ChangedPaths: paths, Outcome: r.Status, StateHash: contractStateHash(*r)}
	body, err := json.Marshal(e)
	if err != nil {
		return err
	}
	artifact, err := s.artifact(r.ID, "contract-event", string(body))
	if err != nil {
		return err
	}
	r.ContractEvents = append(append([]ContractEventRef(nil), old.ContractEvents...), ContractEventRef{Revision: r.Revision, Hash: digest(string(body)), Artifact: artifact})
	return nil
}

func (s *Service) verifyContractEvents(ctx context.Context, r Record) error {
	previous := ""
	var generation int64
	var revision int64
	if len(r.ContractEvents) == 0 && r.ContractGeneration != 0 {
		return errors.New("planning control proof is missing")
	}
	for _, ref := range r.ContractEvents {
		if err := ctx.Err(); err != nil {
			return err
		}
		expectedPath := filepath.Join(s.data, "artifacts", r.ID, "contract-event-"+ref.Hash+".md")
		if ref.Artifact != expectedPath || ref.Revision <= revision {
			return errors.New("invalid planning control event identity")
		}
		b, err := readArtifact(ref.Artifact, 32<<20)
		if err != nil {
			return err
		}
		if digest(string(b)) != ref.Hash {
			return errors.New("planning control event changed")
		}
		var e contractEvent
		if err = json.Unmarshal(b, &e); err != nil {
			return err
		}
		if e.Revision != ref.Revision || e.PreviousHash != previous || e.OldGeneration != generation || e.NewGeneration < generation || e.NewGeneration > generation+1 {
			return errors.New("planning control event chain changed")
		}
		generation = e.NewGeneration
		revision = e.Revision
		previous = ref.Hash
		if ref.Revision == r.Revision && (e.StateHash != contractStateHash(r) || e.NewGeneration != r.ContractGeneration) {
			return errors.New("planning state does not match its control proof")
		}
	}
	if len(r.ContractEvents) > 0 && (revision != r.Revision || generation != r.ContractGeneration) {
		return errors.New("planning control proof is incomplete")
	}
	return nil
}

func readArtifact(path string, limit int64) ([]byte, error) {
	st, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > limit {
		return nil, errors.New("artifact is not a bounded regular file")
	}
	return os.ReadFile(path)
}

func (s *Service) verifyPlanEvidence(ctx context.Context, r Record) error {
	if err := workspace.VerifyRequirementsSnapshot(ctx, r.Snapshot); err != nil {
		return err
	}
	for _, observation := range r.Observations {
		if err := workspace.VerifyRequirementsSnapshot(ctx, observation.Snapshot); err != nil {
			return err
		}
	}
	if r.SkillArtifact != filepath.Join(s.data, "artifacts", r.ID, "plan-review-skill-"+r.SkillHash+".md") {
		return errors.New("captured plan rubric identity changed")
	}
	b, err := readArtifact(r.SkillArtifact, 1<<20)
	if err != nil {
		return err
	}
	if digest(string(b)) != r.SkillHash {
		return errors.New("captured plan rubric changed")
	}
	if p := current(r); p != nil {
		if err := workspace.VerifyRequirementsSnapshot(ctx, p.Snapshot); err != nil {
			return err
		}
		if p.Hash != digest(p.Text) || p.InputHash != p.identity(r.SkillHash) {
			return errors.New("plan input identity changed")
		}
		if p.Artifact != filepath.Join(s.data, "artifacts", r.ID, "plan-"+p.Hash+".md") {
			return errors.New("plan artifact identity changed")
		}
		b, err = readArtifact(p.Artifact, 2<<20)
		if err != nil {
			return err
		}
		if string(b) != p.Text {
			return errors.New("plan artifact changed")
		}
	}
	return nil
}

func (s *Service) verifyAgreementEvidence(ctx context.Context, r Record) error {
	p := current(r)
	if p == nil {
		return errors.New("no agreed plan version")
	}
	if err := s.verifyPlanEvidence(ctx, r); err != nil {
		return err
	}
	if r.Status != "agreed" || r.CodexEndorsed != p.InputHash || len(r.Attempts) == 0 {
		return errors.New("agent-agreed plan is required")
	}
	a := r.Attempts[len(r.Attempts)-1]
	if a.Status != "reviewed" || a.InputHash != p.InputHash || a.Review == nil || a.Review.InputHash != p.InputHash || !a.Review.Endorsed {
		return errors.New("exact completed Claude agreement is required")
	}
	if a.Artifact != filepath.Join(s.data, "artifacts", r.ID, "claude-review-"+digest(a.Review.Report)+".md") {
		return errors.New("Claude agreement artifact identity changed")
	}
	b, err := readArtifact(a.Artifact, 2<<20)
	if err != nil {
		return err
	}
	if string(b) != a.Review.Report {
		return errors.New("Claude agreement artifact changed")
	}
	b, err = readArtifact(r.FinalArtifact, 5<<20)
	if err != nil {
		return err
	}
	expected := fmt.Sprintf("# Planning result\n\nOutcome: %s\nInput: %s\nPlan version: %d\n\n%s\n\n## Plan\n\n%s\n", r.Status, p.InputHash, p.Number, r.Summary, p.Text)
	if string(b) != expected {
		return errors.New("planning agreement result artifact changed")
	}
	if r.FinalArtifact != filepath.Join(s.data, "artifacts", r.ID, "result-"+digest(expected)+".md") {
		return errors.New("planning agreement artifact identity changed")
	}
	for _, f := range r.Findings {
		if f.Material && f.Status != "resolved" {
			return errors.New("material Claude finding remains open")
		}
	}
	for _, f := range r.Responses {
		if f.Material && f.Disposition == "unresolved" {
			return errors.New("material coordinator finding remains open")
		}
	}
	return s.verifyContractEvents(ctx, r)
}

func (s *Service) historyRecord(ctx context.Context, id string, revision int64) (Record, string, error) {
	var r Record
	var raw []byte
	err := s.db.QueryRowContext(ctx, "SELECT document FROM plan_history WHERE id=? AND revision=?", id, revision).Scan(&raw)
	if err != nil {
		return r, "", err
	}
	if err = json.Unmarshal(raw, &r); err != nil {
		return r, "", err
	}
	if r.ID != id || r.Revision != revision {
		return r, "", errors.New("historical planning identity changed")
	}
	return r, digest(string(raw)), nil
}

// agreementRevision finds a real Reconcile event, including records from before
// control-event support. It does not mistake a later no-op Cancel for agreement.
func (s *Service) agreementRevision(ctx context.Context, r Record) (int64, error) {
	for i := len(r.ContractEvents) - 1; i >= 0; i-- {
		ref := r.ContractEvents[i]
		b, err := readArtifact(ref.Artifact, 32<<20)
		if err != nil {
			return 0, err
		}
		var e contractEvent
		if err = json.Unmarshal(b, &e); err != nil {
			return 0, err
		}
		if e.Operation == "reconcile" && e.Outcome == "agreed" && e.NewGeneration == r.ContractGeneration {
			return ref.Revision, nil
		}
	}
	// Existing saved agreements have generation zero and no event at their
	// reconcile revision. Use immutable history and the transition in command log.
	if r.ContractGeneration != 0 {
		return 0, errors.New("no agreement event for current generation")
	}
	rows, err := s.db.QueryContext(ctx, "SELECT revision,document FROM plan_history WHERE id=? AND revision<=? ORDER BY revision DESC", r.ID, r.Revision)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var candidate int64
	key := ""
	for rows.Next() {
		var rev int64
		var raw []byte
		if err = rows.Scan(&rev, &raw); err != nil {
			return 0, err
		}
		var h Record
		if err = json.Unmarshal(raw, &h); err != nil {
			return 0, err
		}
		var c Command
		if len(h.Commands) > 0 {
			c = h.Commands[len(h.Commands)-1]
		}
		if candidate == 0 {
			if h.Status == "agreed" && inputOf(h) == inputOf(r) && c.Operation == "reconcile" {
				candidate = rev
				key = c.RequestID
			}
			continue
		}
		if c.Operation != "reconcile" || c.RequestID != key {
			return candidate, nil
		}
		candidate = rev
	}
	if err = rows.Err(); err != nil {
		return 0, err
	}
	if candidate == 0 {
		return 0, errors.New("no historical reconciliation proof")
	}
	return candidate, nil
}

func contractFromRecord(r Record, proofHash string) Contract {
	return Contract{EndorsedBy: r.EndorsedBy, PlanID: r.ID, RequirementsRoot: r.RequirementsRoot, RepositoryPath: r.RepositoryPath, Requirements: r.Requirements, Plan: *current(r), Snapshot: r.Snapshot, Generation: r.ContractGeneration, AgreementRevision: r.Revision, ProofHash: proofHash, SkillHash: r.SkillHash, SkillArtifact: r.SkillArtifact, AgreementArtifact: r.FinalArtifact, CodexEndorsed: r.CodexEndorsed, Review: r.Attempts[len(r.Attempts)-1], Findings: r.Findings, Responses: r.Responses, Observations: r.Observations, Summary: r.Summary}
}

func (s *Service) verifyAgreementProof(ctx context.Context, r Record) error {
	if err := s.verifyAgreementEvidence(ctx, r); err != nil {
		return err
	}
	rev, err := s.agreementRevision(ctx, r)
	if err != nil {
		return err
	}
	if rev != r.Revision {
		return errors.New("historical proof must identify the successful reconciliation itself")
	}
	return nil
}

// ImplementationContract validates fresh entry. It does not mutate source or
// authorize edits, and is intentionally unavailable as a generic MCP tool.
func (s *Service) ImplementationContract(ctx context.Context, planID string) (Contract, error) {
	var c Contract
	release, err := s.lock(ctx, "state-"+planID)
	if err != nil {
		return c, err
	}
	defer release()
	r, err := s.load(ctx, planID)
	if err != nil {
		return c, err
	}
	if strings.TrimSpace(r.RepositoryPath) == "" {
		return c, errors.New("plan needs an explicit project: attach a target through revised requirements and renewed plan review")
	}
	if err = s.fresh(ctx, r); err != nil {
		return c, err
	}
	if err = s.verifyAgreementEvidence(ctx, r); err != nil {
		return c, err
	}
	rev, err := s.agreementRevision(ctx, r)
	if err != nil {
		return c, err
	}
	proof, proofHash, err := s.historyRecord(ctx, r.ID, rev)
	if err != nil {
		return c, err
	}
	if err = s.verifyAgreementProof(ctx, proof); err != nil {
		return c, err
	}
	if proof.ContractGeneration != r.ContractGeneration || inputOf(proof) != inputOf(r) || proof.Requirements.Hash != r.Requirements.Hash || proof.Snapshot.Hash != r.Snapshot.Hash {
		return c, errors.New("current plan no longer matches its agreement proof")
	}
	return contractFromRecord(proof, proofHash), nil
}

// ValidateImplementationContract checks the plan/requirements contract without
// treating intended implementation source edits as a request to re-plan.
// The implementation service separately validates every current source change.
func (s *Service) ValidateImplementationContract(ctx context.Context, c Contract) error {
	release, err := s.lock(ctx, "state-"+c.PlanID)
	if err != nil {
		return err
	}
	defer release()
	r, err := s.load(ctx, c.PlanID)
	if err != nil {
		return err
	}
	proof, proofHash, err := s.historyRecord(ctx, c.PlanID, c.AgreementRevision)
	if err != nil {
		return err
	}
	if err = s.verifyAgreementProof(ctx, proof); err != nil {
		return err
	}
	expected := contractFromRecord(proof, proofHash)
	if hash(expected) != hash(c) {
		return errors.New("implementation contract proof changed")
	}
	if err = s.verifyContractEvents(ctx, r); err != nil {
		return err
	}
	if r.ContractGeneration != c.Generation || inputOf(r) != c.Plan.InputHash || r.Requirements.Hash != c.Requirements.Hash || r.RepositoryPath != c.RepositoryPath {
		return errors.New("planning contract changed; rebind to fresh agreement")
	}
	switch r.Status {
	case "agreed":
		if r.CodexEndorsed != c.Plan.InputHash {
			return errors.New("current agreement endorsement changed")
		}
	case "needs_review":
		if r.FreshnessReason != "source_drift" || len(r.ContractEvents) == 0 || len(r.FreshnessPaths) == 0 || len(r.FreshnessSourceHash) != 64 || r.FreshnessSourceHash == r.Snapshot.Hash {
			return errors.New("unknown planning invalidation cannot preserve implementation authority")
		}
	default:
		return fmt.Errorf("planning control is %s; implementation contract is no longer active", r.Status)
	}
	if r.FreshnessReason != "" && r.FreshnessReason != "source_drift" {
		return errors.New("planning contract evidence is not current")
	}
	req, ref, err := s.eligible(ctx, c.Requirements.ID)
	if err != nil {
		return err
	}
	if ref.Hash != c.Requirements.Hash {
		return errors.New("implementation requirements changed")
	}
	if req.RepositoryPath != c.RepositoryPath && !pathEqual(req.RepositoryPath, c.RepositoryPath) {
		return errors.New("implementation requirements target changed")
	}
	// Validate immutable evidence even if nobody has called Status since edits.
	if err = s.verifyPlanEvidence(ctx, r); err != nil {
		return err
	}
	return nil
}
