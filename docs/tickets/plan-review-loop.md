# Codex plan review with Claude

**Status:** Implemented and installed on November 13, 2026. Deterministic race tests and a [live Claude planning review](../test-results.md#native-plan-review-in-codex) passed. The original ticket below is retained as requirements history; the [planning guide](../plan-workflow.md) describes the selected behavior.

**Background:** [Remaining Codex workflow](../codex-workflow-roadmap.md). The current requirements-review feature is described in [the usage guide](../requirements-workflow.md).

## Accepted decisions and completion

The user accepted the recommended defaults, approved the implementation plan, and authorized implementation with scoped cleanup. The first release accepts only current reconciled `READY TO PLAN` requirements. It allows three started Claude calls, counting failures and cancellations, with 15 minutes per call and no separate stage budget or automatic no-progress detector. Known preflight rejection and duplicate delivery consume no call. Retry/resume and finite extensions require explicit requests and preserve history.

Agreement requires both agents to endorse the exact reviewed input with no remaining material objection from either agent; human override is a separate outcome. Scope changes return to requirements review, relevant source/design changes require another review, and unrelated changes require reasoning for every changed path, including dependencies and configuration. The native stage returns its plan before application implementation.

Authorized cleanup consolidated duplicate process-group helpers shared by the runner and native bridge, removing their four obsolete platform files. Existing dashboard, GitLab and native handoff callers remain supported. No general legacy-feature retirement or stored-history deletion was included. See [validation evidence](../test-results.md#native-plan-review-in-codex) for the executed checks and live exercise boundaries.

## Problem and outcome

I can now review requirements with Codex and Claude, but the native workflow stops before planning. I want Codex to turn those requirements into a plan, have Claude challenge it, and revise it until the agents agree or reach a limit. I want this to happen in the same Codex conversation so I can steer it when needed.

This ticket adds the planning stage only. Its output is an agreed, versioned implementation plan or an explicit explanation of why the plan is not ready. It stops before application code changes.

## Inputs and existing behavior

Use a reconciled requirements record from the existing workflow, including its confirmed scope, assumptions, unresolved decisions, evidence references, and gate. Use relevant repository evidence for the plan and record which version was considered.

The current integration already supplies shared requirements skills, local MCP tools, a read-only Claude runner, snapshots, versioned evidence, cancellation, and failure handling. The active Codex conversation should remain the planner. There must be no hidden second Codex process that authors the plan instead.

Existing dashboard planning features may provide reusable code. The user must not need that dashboard, a GitLab connection, or an app-to-Codex handoff to use this stage.

## Required behavior

| ID | Requirement | Proposed observable acceptance |
|---|---|---|
| PLAN-1 | Codex drafts a plan from the requirements and repository evidence. | The plan identifies intended changes, relevant code areas, dependencies or risks, and verification for the requirements. Unavailable evidence is stated. |
| PLAN-2 | Claude reviews the plan against the requirements. | Claude receives the exact plan version, relevant requirement/evidence versions, and sufficient source context. Its findings return to the current Codex conversation. |
| PLAN-3 | Codex evaluates Claude's findings and revises where appropriate. | Each material finding is incorporated, rejected with evidence, or left unresolved. Codex can explain why a suggestion should not be followed. |
| PLAN-4 | Review continues until agreement or a finite limit. | Claude reviews the latest revised plan before agreement is recorded. A stale response cannot approve a newer plan. |
| PLAN-5 | The user can intervene from Codex. | A request to stop cancels managed review work; supplied clarifications are incorporated as an explicit revision. Completed evidence remains available. |
| PLAN-6 | The outcome and limits are visible. | Codex reports readiness, outstanding disagreements, rounds used, the relevant plan version, and the next action. A limit, failure, or cancellation is never reported as agreement. |
| PLAN-7 | This slice ends before implementation. | Producing or agreeing on the plan does not edit application code or start a code-review loop. Commits and remote actions remain outside this ticket. |

The requirement column expresses the requested capability. The acceptance column is a proposed way to verify it and should be challenged during requirements review.

## Proposed rules to evaluate

- Start this first version from requirements marked `READY TO PLAN`. A `HOLD` result should return its questions to the user. Whether a `PARTIALLY READY` record may plan a separately confirmed subset is an open decision.
- Define agreement as Codex endorsing the current plan and Claude having no unresolved material concerns about that same version. Optional preferences can remain visible without being treated as blockers.
- Use at most **three Claude reviews per planning stage**, including the first review. This number is a proposal, not a previously selected requirement.
- Keep the existing per-invocation timeout and output bounds. A separate whole-stage time/usage budget is still undecided.
- At a reached limit, return the latest plan, unresolved findings, responses, and choices for the user. Do not start a replacement task or reset a counter automatically to evade the limit.
- Preserve stable finding identities across revisions. A missing finding is not evidence that it was fixed.
- Bind reviews to the captured plan, requirements, and relevant source versions. If the user changes the requirements or source during review, keep the old evidence but identify which conclusions need another review before being used for the current work.
- Repeated disagreement or no material progress may justify stopping before the cap. The exact rule should be simple and explainable.
- Continue automatically between review rounds after the user requests this planning workflow, while respecting an explicit stop. Do not add a mandatory approval click for every round.
- A failed or interrupted Claude call should retain the draft plan and clearly explain the incomplete review. Retrying requires an explicit request; it does not fabricate agreement or discard usage history.

## Decisions for the requirements review

1. **Which requirements gates are eligible?** Should the first version accept only `READY TO PLAN`, or also a human-confirmed subset of `PARTIALLY READY`? Suggested first slice: ready requirements only.
2. **What is the review allowance?** Is three reviews, counting the initial review, the right default? Should there also be a whole-stage time or usage limit?
3. **What establishes agreement?** Is “no unresolved material concerns about the latest plan” sufficient? How should disagreements about severity and human overrides be represented?
4. **What context changes require a fresh plan?** The review should distinguish a new requirement or material source change from unrelated workspace edits.

The later policy for automatically proceeding into code is outside this ticket. This stage always hands back the plan; connecting it to implementation will require the authorization policy described in the roadmap.

## Acceptance scenarios

1. **A clear plan passes immediately:** Codex drafts it, Claude reviews it, both positions refer to that exact version, and the final plan is returned without edits to application code.
2. **Claude finds a missing behavior:** Codex revises the plan, the finding stays traceable, and Claude reviews the revised version before agreement.
3. **Codex rejects a suggestion:** the reason and evidence are retained. If Claude still has a material objection, the outcome does not claim agreement.
4. **The limit is reached:** no further review starts automatically. The user receives the current plan, unresolved issues, and available next steps.
5. **The user stops or clarifies:** cancellation ends managed work. A clarification revises the relevant inputs and prevents an old response from approving the new plan.
6. **Inputs change during review:** a response remains attributable to the version actually reviewed and cannot silently approve changed requirements or source.
7. **Claude fails or the service restarts:** the plan and completed history survive; failure is visible and no paid call is silently retried.
8. **A duplicate request arrives:** it does not spend another review round or launch duplicate Claude work for the same submission.
9. **There is no GitLab access or the workspace is dirty:** supplied context and eligible local evidence remain usable; existing changes are preserved.

Use deterministic tests for state transitions, bounds, versioning, duplicate handling, and interruption. Then verify a real local Claude plan review through the Codex integration. The planning exercise must leave the application candidate unchanged.

## Outside this ticket

Application implementation, the code-review/fix loop, general ad hoc Claude consultation, Git operations, deployment, new dashboards, automatic history cleanup, and removal of legacy features belong to separate work. This ticket may reuse their infrastructure without implementing their product behavior.

## How to try the requirements feature

```text
$engineering-requirements

Read docs/tickets/plan-review-loop.md as my ticket and include its contents
in the review input. Use docs/codex-workflow-roadmap.md as background.
Review this planning-stage scope with Claude, challenge the proposed defaults,
and bring me any decisions you cannot resolve. Do not implement yet.
```
