---
name: engineering-requirements
description: Review pasted software requirements in the current Codex conversation, obtain an independent Claude Code assessment, and reconcile both into traceable requirements. Use when the user requests a paired requirements review or invokes this workflow before planning. Ends at requirements readiness; does not implement code or run plan/code-review loops.
---

# Requirements review with Claude

Keep this Codex conversation in charge. Use the `developeragent_requirements` MCP tools; do not launch another Codex agent to stand in for this conversation. Accept pasted ticket text and additional context from any source. GitLab is optional and must not be required.

The legacy field `codex_assessment` holds the lead's assessment. Supply your own assessment for a new review. Attribute a saved assessment to `assessment_host` and a saved reconciliation to `reconciled_by`. Historical lead positions from before host attribution belong to `codex`.

## Capture and review

1. Call `requirements_begin` with the user's original `context` and the current `repository_path` when repository evidence is relevant. Preserve the wording and distinguish supplied facts from your own interpretation. Context-only review is supported by omitting the path. The result identifies the immutable input, skill, and snapshot.
2. Read the exact shared requirements-review instructions from `artifacts.skill` and the original input from `artifacts.context`. Review the returned `snapshot.path`, not changing live files. Apply the canonical skill and its bundled output template. State the omitted evidence listed in `snapshot.skipped`; an omitted or unavailable file is not verified evidence.
3. Write your initial assessment in this conversation. Do not write it, prior reviews, or coordination notes into the repository or Claude's snapshot. Call `requirements_review` with `id` and your complete Markdown `codex_assessment`. This persists your report separately and starts one fresh, independent Claude review using only the original input, shared skill, and snapshot.
4. Use `requirements_status` with `id` and `wait_seconds: 20` to retrieve progress and the completed `claude_assessment`. Keep the user informed during a long review and use the bounded wait instead of rapidly polling. A failed, canceled, or interrupted review is incomplete, not agreement. Preserve the saved lead assessment and explain the specific failure; do not launch another paid call automatically.

## Reconcile in Codex

Compare the two assessments against the captured evidence. Keep the requirements matrix, source/evidence labels, testable acceptance criteria, assumptions, unavailable evidence, and decisions required by the shared skill. Label proposed acceptance criteria as proposals. Present its GitLab clarification section as **Questions for the requester**; no GitLab connection or posting is implied.

For every item in `claude_assessment.concerns`, record exactly one decision with:

- `concern_id`: the original concern ID;
- `disposition`: `incorporated`, `rejected`, or `unresolved`;
- `rationale`: the change made, evidence supporting rejection, or the question and owner needed to resolve it.

Do not discard a material concern because one model sounds more confident. Reject suggestions using evidence, and send unresolved business decisions to the user. A single independent Claude pass does not mean Claude approved your final merged wording.

Call `requirements_reconcile` with `id`, the latest `expected_revision`, the complete Markdown `final_assessment`, `decisions`, and a `gate` of `READY TO PLAN`, `PARTIALLY READY`, or `HOLD`. Use `READY TO PLAN` only when no material concerns remain unresolved. If the service reports stale or superseded input, inspect the latest status before continuing; never overwrite a newer result.

Finish in this conversation with the reconciled requirements, consequential differences, consolidated questions, final gate, and links to the saved reports. A review can successfully conclude at `HOLD`. This workflow ends at requirements readiness and does not authorize planning, application changes, commits, pushes, or ticket updates.

## Intervention and revised context

- When the user asks to stop the review, call `requirements_cancel` with its `id`; explain whether a managed Claude run was stopped. Stopping a Codex turn alone does not prove a background Claude process was canceled.
- Clarifications or changed requirements create a new immutable input revision: call `requirements_begin` with `previous_id`, the updated full context, and the repository path if needed. Retain the original wording plus clearly attributed user answers. Do not silently reuse earlier reports for changed input.
- A canceled, failed, or interrupted review can be rerun only when the user asks, by starting a new revision. Retain completed evidence from earlier revisions.
- If the MCP tools or shared skill are unavailable, explain the missing setup and the `engineer setup --user` command. Do not substitute a simulated Claude review or claim a cross-review occurred.

## Paired project reviews

In an enabled project, Claude performs the formal review. A new Codex-led attempt asks Neon High for a separate advisory. A new Antigravity-led attempt asks Codex.

After the formal review starts, use `advisory_status` with stage `requirements`, the stage record ID and the accepted attempt number. Label the advisory with the returned `provider` and the `actual_model` when available, including when another chat started the attempt. On older Codex installations exposing only `neon_status`, use that lookup. Status never starts a review or spends a Claude attempt. Report pending, completed, skipped, failed, canceled or interrupted advisories separately from Claude. A pending advisory can finish independently and cannot block or approve a transition. Unconfigured or historical records with no advisory need no notice.

In an enabled project both reviewer CLIs use the actual checkout with the user's ordinary permissions. Distinguish saved evidence from live observations and report any source change or unverified coverage. A reviewer may have access beyond the captured files.
