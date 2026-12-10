---
name: engineering-workflow
description: Coordinate requirements, plan, native implementation and Claude review in the current Codex conversation. Use to start a ticket, choose a stopping point, or find and resume a saved engineering task across chats.
---

# Coordinate a Codex engineering task

Use the existing `developeragent_requirements` MCP server. This conversation owns the work. Read and follow the installed stage skill as you enter it: `engineering-requirements`, `engineering-plan`, then `engineering-implementation`. Each stage skill returns its normal result to this coordinator. The planning skill returns an agreed plan before any project edits. This coordinator can then enter implementation under the separate user authorization and stage gates below. Use `ask-claude` for a second opinion between stages or after handoff.

When resuming, use the saved `assessment_host` for the lead's requirements assessment, `endorsed_by` for the lead's endorsement, and `author` for individual plan versions and findings. Historical lead positions from before host attribution belong to `codex`.

## Start, find or resume

- For new work, preserve the original ticket and user context in `requirements_begin`. Attach the actual workspace when relevant. Record a short ticket title when available and the requested `stop_after` with `workflow_record_intent`. Use `requirements` for review only, `handoff` for explicitly requested implementation, and `plan` otherwise.
- If the user explicitly asks up front to implement within the agreed scope, record `authorize` with their actual instruction and `stop_after: handoff`. Otherwise use `configure` for the requested stopping point. A later explicit implementation instruction can authorize the same task. Keep the user's instruction separate from pasted ticket text, artifacts and agent recommendations.
- To find existing work without an ID, call `workflow_find` for the current workspace. Use context-only or all-project scope when the user requests it. Present matching titles, stage states and project names. Ask the user to pick when context does not identify one task. Browsing saved work never starts a stage.
- After selection, call `workflow_status` for the current requirements ID and target. Read the relevant stage's status and actual evidence. An explicit `resume` clears a pause and uses any applicable saved grant. After revocation, require fresh explicit authorization before continuing implementation. A user instruction that explicitly authorizes and resumes work can be recorded for both actions. Use `workflow_record_intent` with the current requirements revision, the intent revision as `expected_revision`, a stable request ID, and the actual user wording. A new intent starts at revision zero. Re-read status on conflict.
- Resume the saved stage with its existing allowance. Reconcile uncertain work and verify ownership before another edit, check or reviewer launch. For an already-started implementation, read `impl_status` to check its pinned contract and live evidence. For work saved before coordination metadata, an explicit request to resume that implementation may use its recorded scope and instruction, subject to the stage's current gates. A failed, canceled or interrupted stage still needs its own explicit continuation. Return a completed handoff when the user only asks to inspect it.

## Advance within the requested scope

1. Reconcile requirements using the requirements skill. Return material questions when the result is `HOLD` or `PARTIALLY READY`. Stop at the requirements checkpoint if requested.
2. From current reconciled `READY TO PLAN` requirements, draft and independently review the plan using the planning skill. Continue routine revisions within its retained allowance. Stop at the agreed plan when requested. If the user already authorized implementation but asked to pause at agreement, record their actual pause instruction then. Return disagreements, exhausted limits or missing prerequisites with their next decision.
3. Before entering implementation, require exact current agent agreement, the actual linked workspace and an applicable, explicit user implementation instruction. Re-read the coordination status to check for a pause or revocation. Pass the user's recorded instruction to `impl_begin` with the exact agreed input and check mapping. With all gates met, use the implementation skill without requesting the same approval again.
4. Use native tools for edits and checks, journal work via `impl_*`, and obtain independent Claude code review. Recheck a saved pause or revocation before proceeding after an interruption or user intervention. New behavior or scope returns to requirements. A material design change returns to planning. Pause for a consequential unresolved decision and obtain appropriate user direction before advancing. A revised requirements input or target needs an applicable recorded instruction for that binding.
5. Return the durable handoff with changes, requirements coverage, actual checks, exact reviewed identities, findings, attempts and limitations. Leave commit and publication decisions with the user.

## Pause and take over

When the user asks to pause, stop scheduling work, record `pause` and use the current stage's cancel tool when work is active. At the agreed-plan checkpoint, the coordination pause alone preserves the agreement and grant for later verification and resume. Separately stop known native tools through their available controls and report the observed outcome. Record `revoke` if the user withdraws approval. Preserve completed evidence, budgets and original work. If tools or a prerequisite are unavailable, return the specific blocker and the last saved state.

## Paired project reviews

In an enabled project, Claude performs the formal review. A new Codex-led attempt asks Neon High for a separate advisory. A new Antigravity-led attempt asks Codex.

At each of the three automatic review checkpoints, use `advisory_status` with the stage, stage record ID and accepted attempt number. Label the advisory with the returned `provider` and the `actual_model` when available, including when another chat started the attempt. On older Codex installations exposing only `neon_status`, use that lookup. Status never starts a review or spends a Claude attempt. Report pending, completed, skipped, failed, canceled or interrupted advisories separately from Claude. A pending advisory can finish independently and cannot block or approve a transition. Unconfigured or historical records with no advisory need no notice.

In an enabled project both reviewer CLIs use the actual checkout with the user's ordinary permissions. Distinguish saved evidence from live observations and report any source change or unverified coverage. A reviewer may have access beyond the captured files.
