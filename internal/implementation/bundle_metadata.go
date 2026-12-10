package implementation

import (
	"encoding/json"
	"sort"

	"developeragent/internal/planning"
	"developeragent/internal/runner"
	"developeragent/internal/workspace"
)

// The bundle uses immutable source identities in its journal and contract.
// Full snapshots stay in the local record; the reviewed source trees are
// already available in the bundle.
type reviewSnapshotRef struct {
	Hash string `json:"hash"`
}

type reviewSourceIdentity struct {
	BaseSHA     string   `json:"base_sha,omitempty"`
	FileCount   int      `json:"file_count"`
	Skipped     []string `json:"skipped,omitempty"`
	Directories []string `json:"directories,omitempty"`
}

type reviewSourceIndex struct {
	Baseline  reviewSnapshotRef               `json:"baseline"`
	Candidate reviewSnapshotRef               `json:"candidate"`
	Contract  reviewSnapshotRef               `json:"contract"`
	Snapshots map[string]reviewSourceIdentity `json:"snapshots_by_hash"`
}

func (i reviewSourceIndex) reference(snapshot workspace.Snapshot) reviewSnapshotRef {
	if snapshot.Hash != "" {
		if _, exists := i.Snapshots[snapshot.Hash]; !exists {
			i.Snapshots[snapshot.Hash] = reviewSourceIdentity{
				BaseSHA: snapshot.BaseSHA, FileCount: len(snapshot.Files), Skipped: snapshot.Skipped,
			}
		}
	}
	return reviewSnapshotRef{Hash: snapshot.Hash}
}

type reviewOperation struct {
	Operation
	Before           reviewSnapshotRef `json:"before"`
	After            reviewSnapshotRef `json:"after"`
	NativeEvidenceID string            `json:"native_evidence_id,omitempty"`
}

type reviewPlanVersion struct {
	planning.PlanVersion
	Snapshot reviewSnapshotRef `json:"snapshot"`
}

type reviewSourceObservation struct {
	planning.SourceObservation
	Snapshot reviewSnapshotRef `json:"snapshot"`
}

type reviewContract struct {
	planning.Contract
	Plan         reviewPlanVersion         `json:"plan"`
	Snapshot     reviewSnapshotRef         `json:"snapshot"`
	Observations []reviewSourceObservation `json:"observations"`
}

func reviewSourceTrees(r Record, candidate workspace.Snapshot) map[string]workspace.Snapshot {
	sources := map[string]workspace.Snapshot{"source": candidate, "baseline": r.Baseline}
	if r.Contract.Snapshot.Hash != r.Baseline.Hash && r.Contract.Snapshot.Hash != candidate.Hash {
		sources["contract-source"] = r.Contract.Snapshot
	}
	return sources
}

func reviewDocuments(r Record, p Candidate, diff string, evidence []Operation) (map[string][]byte, error) {
	index := reviewSourceIndex{Snapshots: make(map[string]reviewSourceIdentity)}
	index.Baseline = index.reference(r.Baseline)
	index.Candidate = index.reference(p.Snapshot)
	index.Contract = index.reference(r.Contract.Snapshot)
	for directory, snapshot := range reviewSourceTrees(r, p.Snapshot) {
		if snapshot.Hash == "" {
			continue
		}
		entry := index.Snapshots[snapshot.Hash]
		entry.Directories = append(entry.Directories, directory)
		sort.Strings(entry.Directories)
		index.Snapshots[snapshot.Hash] = entry
	}
	contract := reviewContract{
		Contract: r.Contract,
		Plan:     reviewPlanVersion{PlanVersion: r.Contract.Plan, Snapshot: index.reference(r.Contract.Plan.Snapshot)},
		Snapshot: index.Contract,
	}
	for _, observation := range r.Contract.Observations {
		contract.Observations = append(contract.Observations, reviewSourceObservation{
			SourceObservation: observation, Snapshot: index.reference(observation.Snapshot),
		})
	}
	native := make([]reviewOperation, 0, len(evidence))
	selected := make(map[string]bool, len(evidence))
	for _, op := range evidence {
		selected[op.ID] = true
		native = append(native, reviewOperation{Operation: op, Before: index.reference(op.Before), After: index.reference(op.After)})
	}
	var journal []reviewOperation
	for _, op := range r.Operations {
		entry := reviewOperation{Operation: op, Before: index.reference(op.Before), After: index.reference(op.After)}
		if selected[op.ID] && op.Evidence != nil {
			entry.NativeEvidenceID = op.ID
			entry.Evidence = nil
		}
		journal = append(journal, entry)
	}
	docs := map[string][]byte{
		candidateDiffFile: []byte(diff),
		"evidence-map.md": []byte(`# Review evidence

Source references carry the captured hash. Find that hash in source-identities.json for the file count, exclusions, and any corresponding bundle directory. The source and baseline trees contain their full file inventories and contents. References with no bundle directory identify intermediate captures recorded in the local workflow. An empty hash means no capture was recorded.

operations.json lists every recorded operation. When a row has native_evidence_id, its outcome details are in the row with that id in native-evidence.json. That file contains the selected check records, including their full reported outputs.

contract.json contains the saved requirements and plan. review-context.json contains scope, limitations, prior findings, and responses for this candidate.
`),
	}
	reviewContext := map[string]any{
		"prior_findings": p.Findings,
		"scope_reason":   p.ScopeReason, "limitations": p.Limitations,
		"blocking_limitations": p.BlockingLimitations, "check_ids": p.CheckIDs,
	}
	if p.Author == "" {
		reviewContext["codex_responses"] = p.Responses // Keep the legacy evidence format reproducible.
	} else {
		reviewContext["candidate_author"] = p.Author
		reviewContext["coordinator_responses"] = p.Responses
	}
	payloads := map[string]any{
		"contract.json": contract, "native-evidence.json": native, "coverage.json": p.Coverage,
		"operations.json": journal, "checks.json": p.Checks, "source-identities.json": index,
		"check-applicability.json": p.CheckApplicability,
		"review-context.json":      reviewContext,
	}
	for name, payload := range payloads {
		body, err := json.MarshalIndent(payload, "", "  ")
		if err != nil {
			return nil, err
		}
		docs[name] = []byte(runner.Redact(string(body)))
	}
	return docs, nil
}
