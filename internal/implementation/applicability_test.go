package implementation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckApplicabilityRequiresExplicitScope(t *testing.T) {
	for _, spec := range []CheckSpec{{}, {InputScope: "network"}, {InputScope: "source", InputFiles: []string{"config.json"}}, {InputScope: "files"}, {InputScope: "files", InputFiles: []string{"../other"}}, {InputScope: "unavailable", InputFiles: []string{"state"}}} {
		if err := validateCheckInputs(spec); err == nil {
			t.Fatalf("invalid scope accepted: %#v", spec)
		}
	}
	if err := checkInputBlocker(context.Background(), t.TempDir(), CheckSpec{InputScope: "source"}, Operation{}); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprintCheckInputs(context.Background(), t.TempDir(), CheckSpec{InputScope: "unavailable"}); err == nil {
		t.Fatal("unsupported external state established applicability")
	}
}

func TestCheckApplicabilityDetectsExternalChanges(t *testing.T) {
	repository, external := t.TempDir(), t.TempDir()
	path := filepath.Join(external, "tool-config.json")
	if err := os.WriteFile(path, []byte(`{"format":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	spec := CheckSpec{InputScope: "files", InputFiles: []string{path}}
	fingerprint, err := fingerprintCheckInputs(context.Background(), repository, spec)
	if err != nil {
		t.Fatal(err)
	}
	op := Operation{InputBefore: fingerprint, InputAfter: fingerprint}
	if err = checkInputBlocker(context.Background(), repository, spec, op); err != nil {
		t.Fatal(err)
	}
	for _, value := range fingerprint {
		if strings.Contains(value, "format") {
			t.Fatal("raw external bytes were retained")
		}
	}
	if err = os.WriteFile(path, []byte(`{"format":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = checkInputBlocker(context.Background(), repository, spec, op); err == nil {
		t.Fatal("source-stable external change reused a pass")
	}
	now, err := fingerprintCheckInputs(context.Background(), repository, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err = checkInputBlocker(context.Background(), repository, spec, Operation{InputBefore: fingerprint, InputAfter: now}); err == nil {
		t.Fatal("changed during execution was applicable")
	}
	if err = checkInputBlocker(context.Background(), repository, spec, Operation{}); err == nil {
		t.Fatal("missing before/after fingerprints accepted")
	}
	if err = os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err = checkInputBlocker(context.Background(), repository, spec, Operation{InputBefore: now, InputAfter: now}); err == nil {
		t.Fatal("missing input reused a pass")
	}
}

func TestCheckApplicabilityBindsExecutableMode(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "tool")
	if err := os.WriteFile(path, []byte("tool-version-1"), 0600); err != nil {
		t.Fatal(err)
	}
	spec := CheckSpec{InputScope: "files", InputFiles: []string{"tool"}}
	fingerprint, err := fingerprintCheckInputs(context.Background(), root, spec)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Chmod(path, 0700); err != nil {
		t.Fatal(err)
	}
	if err = checkInputBlocker(context.Background(), root, spec, Operation{InputBefore: fingerprint, InputAfter: fingerprint}); err == nil {
		t.Fatal("executable mode change reused a pass")
	}
}

func TestCheckApplicabilityRejectsCredentialsAndNonregularFiles(t *testing.T) {
	root := t.TempDir()
	for _, name := range []string{".env", "credentials.json", ".claude/.credentials.json", "private.key", "secrets.yaml"} {
		if err := validateCheckInputs(CheckSpec{InputScope: "files", InputFiles: []string{name}}); err == nil {
			t.Fatalf("credential path %s accepted", name)
		}
	}
	ordinary := filepath.Join(root, "ordinary.txt")
	if err := os.WriteFile(ordinary, []byte("api_key=abcdefghijklmnop"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprintCheckInputs(context.Background(), root, CheckSpec{InputScope: "files", InputFiles: []string{"ordinary.txt"}}); err == nil {
		t.Fatal("recognized credential fingerprinted")
	}
	if err := os.WriteFile(ordinary, []byte("harmless"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(ordinary, filepath.Join(root, "alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprintCheckInputs(context.Background(), root, CheckSpec{InputScope: "files", InputFiles: []string{"alias"}}); err == nil {
		t.Fatal("symlink input followed")
	}
	if err := os.Mkdir(filepath.Join(root, "directory"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprintCheckInputs(context.Background(), root, CheckSpec{InputScope: "files", InputFiles: []string{"directory"}}); err == nil {
		t.Fatal("directory input treated as regular evidence")
	}
	credentialDir := filepath.Join(root, ".aws")
	if err := os.Mkdir(credentialDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(credentialDir, "settings"), []byte("not read"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(credentialDir, filepath.Join(root, "directory-alias")); err != nil {
		t.Fatal(err)
	}
	if _, err := fingerprintCheckInputs(context.Background(), root, CheckSpec{InputScope: "files", InputFiles: []string{"directory-alias/settings"}}); err == nil {
		t.Fatal("directory alias bypassed credential-location guard")
	}
}

func TestCheckApplicabilityRejectsOversizeAndCancellation(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "large")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err = f.Truncate(checkInputByteLimit + 1); err != nil {
		t.Fatal(err)
	}
	_ = f.Close()
	if _, err = fingerprintCheckInputs(context.Background(), root, CheckSpec{InputScope: "files", InputFiles: []string{"large"}}); err == nil {
		t.Fatal("oversized fingerprint read accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = fingerprintCheckInputs(ctx, root, CheckSpec{InputScope: "source"}); err == nil {
		t.Fatal("canceled applicability check accepted")
	}
}

func TestCheckApplicabilityCoreExternalChangeRequiresNewEvidence(t *testing.T) {
	ctx := context.Background()
	s, r, _ := coreFixture(t)
	external := filepath.Join(t.TempDir(), "format.json")
	if err := os.WriteFile(external, []byte(`{"format":1}`), 0600); err != nil {
		t.Fatal(err)
	}
	spec := CheckSpec{ID: "external", Required: true, Requirements: []string{"R1"}, PlanReference: "verification", Method: "inspect output with declared formatter configuration", Assumptions: "Only captured source and the declared nonsecret formatter configuration affect this check", InputScope: "files", InputFiles: []string{external}}
	var err error
	r, err = s.Update(ctx, UpdateInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "add-external-check", ScopeReason: "Map the approved output verification to its actual non-source input", AdditionalChecks: []CheckSpec{spec}})
	if err != nil {
		t.Fatal(err)
	}
	r = fixtureCheck(t, s, r, "unit", "passed", "")
	r = fixtureCheck(t, s, r, "edge", "passed", "")
	checkExternal := func(record Record) Record {
		t.Helper()
		record = fixtureIntent(t, s, record, "check", spec.ID, "", nil)
		op := record.Operations[len(record.Operations)-1]
		out, e := s.RecordOperation(ctx, RecordInput{ID: record.ID, ExpectedRevision: record.Revision, RequestID: fmt.Sprintf("record-external-%d", record.Revision), Owner: op.Owner, OperationID: op.ID, Status: "passed", ToolReference: "native/test-session", Method: spec.Method, Output: "Observed expected output with declared formatter configuration", Assumptions: spec.Assumptions})
		if e != nil {
			t.Fatal(e)
		}
		return out
	}
	r = checkExternal(r)
	r = fixtureUpdate(t, s, r, nil)
	if err = s.fresh(ctx, r); err != nil {
		t.Fatal(err)
	}
	original := current(r).InputHash
	if err = os.WriteFile(external, []byte(`{"format":2}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.fresh(ctx, r); err == nil {
		t.Fatal("unchanged source reused changed external input")
	}
	if _, err = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "stale-review"}); err == nil {
		t.Fatal("stale candidate review dispatched")
	}
	r = fixtureUpdate(t, s, r, nil)
	if current(r).InputHash == original || !strings.Contains(current(r).CheckApplicability[spec.ID], "stale") {
		t.Fatal("recapture did not bind stale check applicability")
	}
	metadata, err := os.ReadFile(filepath.Join(current(r).Bundle.Path, "check-applicability.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(metadata), "stale") {
		t.Fatal("review bundle omitted stale applicability")
	}
	if _, err = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review-stale-evidence"}); err != nil {
		t.Fatal(err)
	}
	r = awaitReview(t, s, r.ID)
	r, err = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "incomplete-external", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "External configuration changed; the old check cannot establish readiness."})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status == "ready" || r.FinalArtifact == "" {
		t.Fatal("stale external check either became ready or lost incomplete handoff")
	}
	// A newly executed, applicable check plus exact-candidate review restores
	// readiness; mere source equality or an endorsement never does.
	r = checkExternal(r)
	r = fixtureUpdate(t, s, r, nil)
	if _, err = s.Review(ctx, ReviewInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "review-new-evidence"}); err != nil {
		t.Fatal(err)
	}
	r = awaitReview(t, s, r.ID)
	r, err = s.Reconcile(ctx, ReconcileInput{ID: r.ID, ExpectedRevision: r.Revision, RequestID: "ready-external", InputHash: current(r).InputHash, CodexEndorsed: true, Summary: "Checks rerun against the current declared inputs and the current candidate reviewed."})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != "ready" {
		t.Fatalf("new current evidence did not become ready: %s %v", r.Status, r.Blockers)
	}
}
