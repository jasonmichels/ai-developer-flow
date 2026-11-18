package implementationmcp

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"developeragent/internal/implementation"
	"developeragent/internal/planning"
	"developeragent/internal/requirements"
	"developeragent/internal/runner"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type requirementsReviewer struct{}

func (requirementsReviewer) Run(context.Context, runner.Request) (runner.Result, error) {
	return runner.Result{}, nil
}

type planBackend struct{ called bool }

func (b *planBackend) Begin(_ context.Context, _ planning.BeginInput) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}
func (b *planBackend) Update(_ context.Context, _ planning.UpdateInput) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}
func (b *planBackend) Review(_ context.Context, _ planning.ReviewInput) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}
func (b *planBackend) Reconcile(_ context.Context, _ planning.ReconcileInput) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}
func (b *planBackend) Continue(_ context.Context, _ planning.ContinueInput) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}
func (b *planBackend) Status(_ context.Context, _ string) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}
func (b *planBackend) Cancel(_ context.Context, _ string) (planning.Record, error) {
	b.called = true
	return planning.Record{ID: "plan"}, nil
}

type routingBackend struct {
	called      string
	input       any
	statusCalls int
	running     bool
}

func (b *routingBackend) result(name string, in any) (implementation.Record, error) {
	b.called, b.input = name, in
	return implementation.Record{ID: "stage", Revision: 3, Status: "draft", Allowance: 3}, nil
}
func (b *routingBackend) Begin(_ context.Context, in implementation.BeginInput) (implementation.Record, error) {
	return b.result("begin", in)
}
func (b *routingBackend) Intent(_ context.Context, in implementation.IntentInput) (implementation.Record, error) {
	return b.result("intent", in)
}
func (b *routingBackend) RecordOperation(_ context.Context, in implementation.RecordInput) (implementation.Record, error) {
	return b.result("record", in)
}
func (b *routingBackend) Update(_ context.Context, in implementation.UpdateInput) (implementation.Record, error) {
	return b.result("update", in)
}
func (b *routingBackend) Review(_ context.Context, in implementation.ReviewInput) (implementation.Record, error) {
	return b.result("review", in)
}
func (b *routingBackend) Reconcile(_ context.Context, in implementation.ReconcileInput) (implementation.Record, error) {
	return b.result("reconcile", in)
}
func (b *routingBackend) Rebind(_ context.Context, in implementation.RebindInput) (implementation.Record, error) {
	return b.result("rebind", in)
}
func (b *routingBackend) Continue(_ context.Context, in implementation.ContinueInput) (implementation.Record, error) {
	return b.result("continue", in)
}
func (b *routingBackend) Status(_ context.Context, id string) (implementation.Record, error) {
	b.statusCalls++
	result, err := b.result("status", id)
	if b.running {
		result.Status = "running"
	}
	return result, err
}
func (b *routingBackend) Cancel(_ context.Context, id string) (implementation.Record, error) {
	return b.result("cancel", id)
}

func TestCombinedToolsPreserveContractsAndRouteImplementation(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req, err := requirements.Open(t.TempDir(), requirementsReviewer{})
	if err != nil {
		t.Fatal(err)
	}
	defer req.Close()
	plans, impl := &planBackend{}, &routingBackend{}
	serverTransport, clientTransport := mcp.NewInMemoryTransports()
	serverSession, err := New(req, plans, impl).Connect(ctx, serverTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer serverSession.Close()
	session, err := mcp.NewClient(&mcp.Implementation{Name: "implementation-test", Version: "1"}, nil).Connect(ctx, clientTransport, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	listed, err := session.ListTools(ctx, nil)
	if err != nil || len(listed.Tools) != 22 {
		t.Fatalf("expected 5 requirements, 7 planning, and 10 implementation tools: %#v %v", listed, err)
	}
	want := map[string]bool{}
	for _, name := range []string{"requirements_begin", "requirements_review", "requirements_status", "requirements_reconcile", "requirements_cancel", "plan_begin", "plan_update", "plan_review", "plan_reconcile", "plan_continue", "plan_status", "plan_cancel", "impl_begin", "impl_intent", "impl_record", "impl_update", "impl_review", "impl_reconcile", "impl_rebind", "impl_continue", "impl_status", "impl_cancel"} {
		want[name] = true
	}
	for _, tool := range listed.Tools {
		if !want[tool.Name] {
			t.Fatal("unexpected tool", tool.Name)
		}
		delete(want, tool.Name)
		if tool.Annotations == nil || tool.Annotations.OpenWorldHint == nil || *tool.Annotations.OpenWorldHint != (tool.Name == "requirements_review" || tool.Name == "plan_review" || tool.Name == "impl_review") {
			t.Fatal("incorrect external annotation", tool.Name)
		}
	}
	if len(want) != 0 {
		t.Fatal("missing tools", want)
	}
	result, err := session.CallTool(ctx, &mcp.CallToolParams{Name: "requirements_begin", Arguments: requirements.BeginInput{Context: "Preserve the supplied greeting."}})
	if err != nil || result.IsError {
		t.Fatalf("original requirements call failed: %#v %v", result, err)
	}
	encoded, _ := json.Marshal(result.StructuredContent)
	var original requirements.Record
	if json.Unmarshal(encoded, &original) != nil || original.ID == "" || original.Status != "ready" {
		t.Fatalf("original requirements result changed: %s", encoded)
	}
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "plan_begin", Arguments: planning.BeginInput{RequirementsID: original.ID, RequestID: "plan-1"}})
	if err != nil || result.IsError || !plans.called {
		t.Fatalf("original planning call failed: %#v %v", result, err)
	}
	checks := []implementation.CheckSpec{{ID: "required-1", Requirements: []string{"R1"}, PlanReference: "Acceptance R1", Required: true, Argv: []string{"go", "test", "./..."}, CWD: "/fixture", Assumptions: "Captured source inputs", InputScope: "source"}}
	for _, tc := range []struct {
		name, method string
		input        any
	}{
		{"impl_begin", "begin", implementation.BeginInput{RequirementsID: original.ID, PlanID: "plan", InputHash: "plan-input", RequestID: "begin-1", UserInstruction: "Implement the plan", Checks: checks}},
		{"impl_intent", "intent", implementation.IntentInput{ID: "stage", ExpectedRevision: 3, RequestID: "intent-1", Owner: "session-1", Kind: "edit", SourceHash: "source", ExpectedFiles: map[string]string{"main.go": "before"}, Rationale: "Implement R1"}},
		{"impl_record", "record", implementation.RecordInput{ID: "stage", ExpectedRevision: 3, RequestID: "record-1", Owner: "session-1", OperationID: "operation", Status: "completed", ExpectedFiles: map[string]string{"main.go": "after"}, ToolReference: "native-call-1", Output: "Applied", DurationMS: 7, Assumptions: "observed"}},
		{"impl_update", "update", implementation.UpdateInput{ID: "stage", ExpectedRevision: 3, RequestID: "update-1", Classifications: []implementation.Classification{}, ScopeReason: "R1", Responses: []implementation.Response{}}},
		{"impl_review", "review", implementation.ReviewInput{ID: "stage", ExpectedRevision: 3, RequestID: "review-1"}},
		{"impl_reconcile", "reconcile", implementation.ReconcileInput{ID: "stage", ExpectedRevision: 3, RequestID: "reconcile-1", InputHash: "candidate", Responses: []implementation.Response{}, CodexEndorsed: true, Summary: "Required checks pass"}},
		{"impl_rebind", "rebind", implementation.RebindInput{ID: "stage", ExpectedRevision: 3, RequestID: "rebind-1", PlanID: "plan", InputHash: "revised-input", RequirementsID: original.ID, UserInstruction: "Use the revised scope", Checks: checks}},
		{"impl_continue", "continue", implementation.ContinueInput{ID: "stage", ExpectedRevision: 3, RequestID: "continue-1", UserInstruction: "Try one more review", AdditionalAttempts: 1}},
		{"impl_status", "status", StatusInput{ID: "stage"}},
		{"impl_cancel", "cancel", IDInput{ID: "stage"}},
	} {
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: tc.name, Arguments: tc.input})
		if err != nil || result.IsError || impl.called != tc.method {
			t.Fatalf("%s not routed: %#v %v %s", tc.name, result, err, impl.called)
		}
		if tc.method != "status" && tc.method != "cancel" {
			want, _ := json.Marshal(tc.input)
			got, _ := json.Marshal(impl.input)
			if string(want) != string(got) {
				t.Fatalf("%s changed input: %s != %s", tc.name, got, want)
			}
		}
		encoded, _ = json.Marshal(result.StructuredContent)
		var record implementation.Record
		if json.Unmarshal(encoded, &record) != nil || record.ID != "stage" || record.Allowance != 3 {
			t.Fatalf("invalid structured implementation result: %s", encoded)
		}
	}
	for _, wait := range []int{-1, 21} {
		calls := impl.statusCalls
		result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "impl_status", Arguments: StatusInput{ID: "stage", WaitSeconds: wait}})
		if err == nil && !result.IsError || impl.statusCalls != calls {
			t.Fatal("invalid wait accepted or reached backend", wait)
		}
	}
	impl.called = ""
	result, err = session.CallTool(ctx, &mcp.CallToolParams{Name: "impl_review", Arguments: map[string]any{"id": "stage", "expected_revision": "bad", "request_id": "request"}})
	if err == nil && !result.IsError || impl.called != "" {
		t.Fatal("invalid schema reached implementation backend")
	}
}
