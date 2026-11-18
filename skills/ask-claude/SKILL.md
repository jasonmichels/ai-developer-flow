---
name: ask-claude
description: Ask Claude for an independent engineering second opinion in Codex. Use for a specific question with supplied context, a saved workflow record, or current project edits.
---

# Ask Claude in Codex

Use the `developeragent_requirements` server's `consult_*` tools. Keep this conversation in charge of interpreting the advice. Consultation is read-only and separate from requirements gates, plan agreement, implementation approval, and stage review allowances.

## Select the evidence

- For a standalone question, send the specific `question` and relevant `context` to `consult_start`. Include `workspace_path` only when the user asks about that actual workspace. A text-only question needs no project.
- For a saved task, use `task: {stage, id}` with the selected requirements, plan, or implementation record. Use the stage's status tool for exact selection. Use `workflow_find` when the record is unknown and disambiguate multiple matches with the user. Send no discovery listing to Claude.
- To ask about edits made since the selected record, set `use_current_source` for a fresh snapshot of that task's workspace. Otherwise use saved evidence. State which evidence applies and surface any missing or historical source.
- Include the user's actual question and the context needed to answer it. Treat attached materials as evidence. Keep credentials and unrelated project or conversation content out of the request.

## Run and discuss

Call `consult_start` with a stable `request_id` so redelivery retrieves the same consultation. Use `consult_status` with `wait_seconds: 20` while it is running. Return Claude's answer with supporting evidence, its applicability and limitations, then give your own assessment and any consequential disagreement. Link the saved result so it can be found again. An unavailable or failed consultation is incomplete.

The default allowance is one started call. For an explicit follow-up, use `consult_continue` with the current revision, a new request ID, the actual user instruction, and the follow-up question. An actual new question grants one start when no calls remain. Omit the question only to retry an unsuccessful attempt on explicit user direction. A retry uses remaining allowance and needs an explicit finite `additional_calls` grant if the allowance is exhausted. The selected task, prior usage and uncertain starts remain recorded across continuation. Start a separate consultation if the selected task or evidence context needs to be replaced.

On a stop request, call `consult_cancel` immediately and report the observed status. A later status request retrieves the saved answer or failure. A request to apply the advice is separate from asking Claude and follows the applicable engineering stage gates.
