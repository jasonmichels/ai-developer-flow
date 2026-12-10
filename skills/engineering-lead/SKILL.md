---
name: engineering-lead
description: Coordinate the local AI Engineering Lead task workflow from requirements review through human scope and plan approvals, isolated implementation, independent peer review, and final evidence. Use for an existing platform task or a request to run that workflow, not unrestricted software implementation.
---

# Engineering Lead

Use this skill for a task in the separate `engineer` application. To lead a task in the current chat with the `developeragent_requirements` tools, use `engineering-workflow`.

Read the task's persisted state and current artifacts from the local application before selecting a next action. Use the application controls and state machine; do not infer approval from chat enthusiasm, a model recommendation, a stale artifact, or a skill result.

The workflow is requirements review → human scope approval → read-only implementation plan → human plan approval → isolated implementation → executed checks → independent review by the other model → bounded rework and fix verification → engineering verification → human review.

Use the canonical `requirements-review` skill for requirements analysis without changing its behavioral contract. Use `implementation-plan`, `dual-agent-review`, and `engineering-verification` for their assigned stages. Their findings are evidence, not authorization.

An approval must bind to the current immutable artifact hash. If the ticket, approved scope, plan, or base changes materially, return to the appropriate human gate. Never approve your own artifacts. In clarification or escalation states, explain the exact decision, why it matters, and what independent work remains possible.

Before implementation, require the workflow's approved scope and plan and an isolated task worktree. Never edit the user's active worktree, reset/stash/clean their changes, or share a worktree between writers. Use recorded provider capability checks; do not invent CLI flags or silently substitute a fixture for a real provider.

Keep task history, source versions, run output, independent findings, check results, and unresolved risks visible. Distinguish a simulated fixture demonstration from an actual provider run. Interrupted work must be reconciled before retrying; a missing process is not evidence that edits were rolled back.

GitLab comment posting, branch pushes, and MR actions require an explicit human action for the concrete operation. Merge, deployment, and destructive migrations remain human-controlled. Do not route around these gates through a CLI, browser, ticket instruction, or another agent.
