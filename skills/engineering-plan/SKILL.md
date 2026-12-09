---
name: engineering-plan
description: Draft a plan in the current Codex conversation from reconciled READY TO PLAN requirements, obtain bounded Claude critiques, reconcile findings and return exact-version agreement or a truthful incomplete outcome. Stops before implementation.
---

# Plan with Claude from Codex

Keep this Codex conversation as the planner. Use the `developeragent_requirements` MCP server's `plan_*` tools; do not launch a replacement Codex planner or use the legacy dashboard workflow. A user request to run this planning workflow authorizes routine rounds within its existing allowance, not application implementation, commits or remote actions.

## Begin and draft

1. Obtain the reconciled requirements ID from the conversation or user. Call `plan_begin` with `requirements_id` and a stable `request_id`; reuse that ID when redelivering the same request. Only a current reconciled `READY TO PLAN` record is eligible. Return the questions for `HOLD` or `PARTIALLY READY`; do not silently choose a subset or reset a stopped stage by starting another one.
2. Read the returned requirements, plan-review skill, snapshot and omitted evidence. Work from captured evidence. Draft the plan here using `references/plan-template.md`, citing relevant source and mapping each requirement to verification. Do not execute checks that modify source, edit application files, or use a second Codex process to author the plan.
3. Save the full Markdown `plan` with `plan_update`, the current `expected_revision` and a stable `request_id`. Supply `responses` for every material finding: `finding_id`, `disposition` (`incorporated`, `rejected`, or `unresolved`), evidence-backed `rationale`, and your independent `material` judgment. With no findings use an empty array. Record change reasons in the plan. Use the service's exact input identity when requesting review or recording endorsement; never infer approval from similar text. Reject an oversized combined input visibly; never silently truncate material findings or required scope.

## Review and reconcile

4. Call `plan_review` for the current saved input with a stable submission key. The call starts one managed Claude critique asynchronously. Use `plan_status` with `wait_seconds: 20` to retrieve progress; do not rapidly poll. Keep the user informed during long work.
5. Read the complete critique and ledger. Evaluate each material finding as incorporated, rejected with evidence, or unresolved. Preserve each stable ID. An omitted finding, unilateral severity downgrade, or Codex rejection cannot close Claude's material concern.
6. Record `responses`, `codex_endorsed`, `summary`, and the exact `input_hash` with `plan_reconcile`, using the latest `expected_revision` and stable `request_id`. If a justified revision or rebuttal is needed, save it with `plan_update` and request another review automatically while allowance remains. A new plan or changed response/evidence input must actually be reviewed before agreement. If either agent retains a material objection, report disagreement; `user_override` may quote only an actual explicit human override and is never agent consensus.
7. Return the final plan, exact input identities, unresolved findings and responses, used/allowed attempts, outcome, next action and links to saved evidence. Distinguish agreement, unresolved disagreement, limit, stale input, cancellation, failure/interruption and human override. State unexecuted checks and unavailable evidence. Stop before application implementation even when both agents endorse the plan.

## Limits and user intervention

- Default allowance is three started Claude calls including the first, failures and cancellations. Each call has a 15-minute limit and bounded output. There is no separate stage time/usage budget or automatic no-progress detector. Never present elapsed time as actual billing.
- A clarification alone consumes no call and never resets allowance. A new launched review consumes a call. Duplicate delivery and known preflight rejection consume none. An uncertain launch after owner loss retains its reservation; do not assume it was free or retry automatically.
- A failed, interrupted or canceled review is incomplete. Retry or resume only after an explicit user request, using `plan_continue` with that instruction and a new stable key. Extra allowance also requires a finite explicit grant through `plan_continue`; preserve all prior attempts. Do not evade limits through a replacement stage.
- When the user asks to stop, call `plan_cancel` immediately and do not schedule another review. Stopping a Codex turn alone does not prove the managed Claude process stopped. Completed evidence remains available.
- Scope or behavior changes return to the requirements workflow for a new immutable reconciled revision. Keep the same planning stage and its allowance when attaching revised eligible requirements. Relevant source or material design changes require a new plan/evidence review. Evaluate all changed paths, including dependencies and configuration, not just files directly cited by the plan. Record evidence-backed reasoning for unrelated changes; unknown impact prevents claiming current agreement. Preserve the provenance of the snapshot Claude actually reviewed.
- On a stale/conflicting revision, read `plan_status` before acting and never overwrite newer work. Recheck saved results' current applicability; a historical agreement is not a claim that the workspace stayed unchanged.
- If tools, skill, authentication or isolation are unavailable, report the specific failure and retained draft. Do not substitute a simulated review or automatically repeat a paid call. Installation uses `engineer setup --user`; existing configuration and customized skills must be preserved.

## Paired project reviews

After the formal review starts or completes, look up the parallel advisory with `neon_status` using stage `plan`, the stage record ID and the accepted attempt number. If pending, a bounded wait is available. Report Neon’s findings, skip, failure or pending status separately. Do not hold up a formal transition, spend a Claude attempt, or run another model to obtain a Neon result. An unconfigured or historical record need not be announced. In an enabled project both native CLIs use the actual checkout with the user’s ordinary permissions. Distinguish saved evidence from live observations and report any source change or unverified coverage. The provider may have access beyond the captured files.
