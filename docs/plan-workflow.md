# Plan review in Codex

The native planning workflow turns reconciled requirements into a versioned implementation plan in your current Codex conversation. Codex writes the plan, Claude critiques it, and Codex evaluates the findings. It returns the plan and evidence before application implementation.

## Start

Build and install the current command using the same installation as requirements review:

```sh
go build -o bin/engineer ./cmd/engineer
./bin/engineer setup --user
~/.local/share/developeragent/bin/engineer mcp --check
```

Setup adds the shared `plan-review` skill for Codex and local Claude Code and the `engineering-plan` coordinator for Codex. It keeps the existing MCP server name, requirements tools, saved records and unrelated configuration. Managed upgrades refuse customized or unowned conflicts before writing. Reopen the Codex conversation or app if newly installed tools are not visible. The capability check reports the requirements, plan and code-review skill hashes and makes no model call; it does not prove a live provider request will succeed.

After requirements review has produced a current reconciled `READY TO PLAN` record, request:

```text
$engineering-plan
Use requirements review <review ID> to draft a plan and review it with Claude.
Continue within the review allowance and return the plan before implementation.
```

`HOLD`, `PARTIALLY READY`, superseded and incomplete requirements cannot start planning. Return to their questions instead of silently selecting a subset. GitLab, a dashboard, a clean checkout and even Git itself are not required; unavailable repository evidence is stated explicitly.

## What happens

1. The service captures eligible requirements and read-only source evidence. Codex inspects that evidence and drafts a plan in the current conversation.
2. Codex saves the complete plan, including intended changes, affected areas, dependencies, risks, and a requirement-by-requirement verification mapping.
3. Claude reviews the exact saved input. Its critique returns to Codex with stable findings. Codex incorporates findings, rejects them with evidence, or leaves them unresolved.
4. Codex saves justified revisions or rebuttals and continues routine review rounds within the allowance. A changed plan or review input must actually be reviewed before agreement.
5. Codex returns the plan, reviewed identities, outstanding findings, attempts used, outcome, next action and links to saved reports. It does not implement the plan.

A material objection affects requirements, correctness, security, compatibility, feasibility or verification. Either agent's unresolved material objection prevents agreement. Missing findings and unilateral severity downgrades do not close earlier objections. Optional preferences can remain visible. An explicit human override is recorded separately from agent agreement.

## Limits, stops and retry

The initial allowance is **three started Claude calls**, including the first, failures and cancellations. Each call has a 15-minute limit and bounded output. There is no additional whole-stage budget or automatic no-progress detector. Three calls can spend up to about 45 minutes in Claude invocation time; this is not a total chat-time limit or an estimate of charges.

Duplicate delivery and known preflight rejection do not consume a call. A clarification alone consumes nothing and never resets the allowance; reviewing the clarified input does consume a call. Used allowance and previous plans survive source changes, requirements revisions and restarts.

Ask Codex to stop to cancel managed review work and prevent further rounds. Stopping a Codex turn alone does not prove that the managed Claude process stopped. Completed evidence remains available.

Failures, interrupted calls and cancellations never imply agreement and are never retried automatically. Ask explicitly to retry or resume; the next call uses remaining allowance. You may explicitly grant a finite number of additional attempts. The service records that grant without resetting prior usage. A repeated grant request cannot add allowance twice.

A crash near process launch can make it impossible to know whether the call started. The service retains a reservation and reports uncertainty; it does not assume the attempt was free or replay it automatically. Known start, known no-start and uncertain launch remain distinct.

## Changed inputs

Behavior or scope changes return to requirements review for a new immutable reconciled record. The planning stage keeps its identity and allowance when updated to those eligible requirements.

Relevant source or material design changes require new plan/evidence review. Relevance includes dependencies, configuration, verification assumptions and operational constraints, not only files cited directly in the plan. Codex must explain why changed paths are unrelated before retaining conclusions. Unknown impact prevents claiming a current agreed result.

The final result preserves the exact evidence Claude reviewed and records later freshness observations. Read the current status before relying on saved agreement; a historical agreement is not a promise that requirements or the workspace stayed unchanged.

## Tools and stored evidence

The existing `developeragent_requirements` server exposes the five unchanged requirements tools and these seven planning tools:

| Tool | Purpose |
|---|---|
| `plan_begin` | Capture eligible requirements and create or retrieve a stable stage without a model call. |
| `plan_update` | Save a complete plan, finding responses, revised requirements and source-change reasoning. |
| `plan_review` | Start one read-only Claude critique of the current immutable input. |
| `plan_status` | Read plans, findings, allowance and outcome; wait up to 20 seconds for running work. |
| `plan_reconcile` | Record exact-version Codex endorsement and dispositions; derive agreement or an honest unresolved result. |
| `plan_cancel` | Cancel managed work and prevent new automatic rounds. |
| `plan_continue` | Record an explicit retry/resume request or finite allowance extension without launching Claude itself. |

Mutating submissions, except `plan_cancel`, use a stable `request_id`. Redeliver the same ID for the same request; a different payload under that ID conflicts. An explicitly authorized retry gets a new ID even if the plan text is unchanged. Mutations against an existing stage also use its latest `expected_revision`; refresh status after a conflict rather than overwriting newer work. `plan_cancel` accepts only the stage `id`, so stopping managed work does not depend on a previously read revision.

Planning data is private under `<existing --data directory>/planning`, normally `~/.local/share/developeragent/requirements/planning`. The existing requirements database remains in place. Plans, reviews and history are durable; there is no automatic evidence cleanup. The provider receives selected task context by design under the existing [security model](security.md). Read-only process isolation does not prove that arbitrary embedded secrets can always be recognized.

## Verification boundary

Deterministic tests cover state transitions, identity, allowance, duplicate requests, cancellation, stale input, recovery and installation compatibility. A real local Claude planning review is a separate integration exercise using the compiled MCP server and an authenticated installation. Its result must record the actual versions, reports and before/after candidate identity; a capability check or simulated reviewer is not that evidence.

The November 13 live planning exercise completed with one started Claude call, both agents endorsing the same input, and unchanged fixture/application source. See the [validation record](test-results.md#native-plan-review-in-codex) for the exercise, race tests and installation checks. Live multi-round disputes and a complete implementation/code-review workflow were not exercised by that fixture.

The native planning stage ends with a returned plan. An explicit implementation request can continue through the [implementation and code-review workflow](implementation-workflow.md), or you can give that instruction up front with [the connected workflow](engineering-workflow.md). Use `$ask-claude` for a separate consultation. Commit and publication decisions stay with you.
