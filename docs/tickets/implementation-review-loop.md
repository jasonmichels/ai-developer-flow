# Native Codex implementation and Claude code review

**Status:** Draft for requirements review. The defaults and acceptance criteria below are proposals to evaluate with Claude. This ticket does not itself authorize implementation.

**Background:** [Remaining Codex workflow](../codex-workflow-roadmap.md), especially native implementation, code review and final handoff. The [requirements guide](../requirements-workflow.md) and [planning guide](../plan-workflow.md) describe the stages already available.

## Problem and outcome

I can now review requirements and agree on a plan with Codex and Claude. I want to continue from that plan into implementation in the same Codex conversation. Codex should write the code, run appropriate checks, ask Claude to review the changes, and address findings until the work is ready for my review or the loop reaches a clear stopping point.

I want routine implementation and review rounds to proceed without asking me to approve every step. I should still be able to stop, clarify, redirect or take over. When the loop finishes, I want the changes, test results, remaining concerns and review history so I can inspect the work and decide how to commit.

This ticket covers implementation, a bounded Claude code-review/fix loop, and the final handoff. It does not add automatic commits, publishing or deployment.

## Inputs and existing behavior

Start from a current reconciled `READY TO PLAN` requirements record, its current agreed implementation plan, an available local project, and the user's instruction to implement that plan and run the review loop. Record the exact requirements and plan versions covered by that instruction.

The existing native workflow supplies immutable requirements and plans, source snapshots, stable findings, bounded read-only Claude calls, cancellation and durable evidence. Its planning stage deliberately returns control before application changes. Preserve that behavior; implementation starts only when the user requests it.

Keep the current Codex conversation as the implementer. The companion coordinates reviews and evidence; it must not launch a hidden replacement Codex implementation session. No dashboard, GitLab connection, clean checkout, automatic commit or mandatory worktree should be needed. An ordinary local folder is a valid project; unavailable Git evidence must be stated. A context-only plan without an editable project cannot be implemented until a target is supplied.

Existing dashboard implementation/review code may offer reusable infrastructure. Its presence does not establish that the native behavior already exists or that its approval and staging rules are appropriate here. Choose tool names, storage layout and reuse strategy during planning.

## Required behavior

| ID | Requirement | Proposed observable acceptance |
|---|---|---|
| IMPL-1 | Enter implementation only with eligible requirements, an applicable agreed plan and user authorization. | Record their identities and the user's instruction. Readiness or plan agreement alone starts no application edits. Stale, incomplete or disputed inputs produce a specific next action. |
| IMPL-2 | Codex implements in the current conversation using the project's normal tools. | The user can inspect and steer the work directly. No replacement Codex author, dashboard handoff or GitLab dependency is introduced. |
| IMPL-3 | Preserve existing work and distinguish task changes. | Capture the starting file state, including relevant untracked files and existing edits. Attribute additions, modifications and deletions relative to that baseline, retain review context and detect conflicting subsequent edits before overwriting them. Never reset the user's work to obtain a clean diff. |
| IMPL-4 | Implement the agreed scope and route material discoveries appropriately. | Routine fixes stay within the authorized loop. A new behavior/scope decision returns to requirements review; a material design deviation returns to planning. Record the reason and retain prior evidence. |
| IMPL-5 | Execute and record appropriate verification. | Map the plan's acceptance checks to actual commands, working directories, candidate identity and results. Distinguish passed, failed, canceled, unexecuted and unavailable checks. Record limitations and pre-existing failures. Do not silently remove or weaken a check to obtain a pass. |
| IMPL-6 | Claude independently reviews the actual candidate. | Supply exact requirements/plan identities, the task diff, sufficient captured source and available check results. Claude's first pass excludes Codex's verdict about its own implementation. The review is read-only and returns to this conversation. Omitted evidence is explicit. |
| IMPL-7 | Codex evaluates findings and makes justified fixes. | Give material findings stable IDs and record each as fixed, rejected with evidence or unresolved. Preserve findings across rounds. Claude reviews the changed candidate before its earlier concern can be treated as verified fixed. Omission or a unilateral severity downgrade does not close an objection. |
| IMPL-8 | Continue routine review/fix rounds within a finite allowance. | Show attempts used, the limit and next action. A reached limit returns the latest candidate and outstanding findings. Duplicate delivery cannot launch or spend twice; restarting or revising inputs cannot reset usage. |
| IMPL-9 | Bind readiness to the final candidate and its evidence. | Both agents endorse the same current review input with no unresolved material objection. Required checks support that candidate. Later relevant edits invalidate affected review/check conclusions. Failed, missing or stale required evidence cannot produce an unqualified ready result. |
| IMPL-10 | Support interruption, clarification and manual takeover. | Stop managed work and further rounds when asked, retaining files and completed evidence. Explain what was actually canceled and any cancellation limit. Resume only on an explicit request; recheck inputs before continuing. Manual edits remain possible and trigger freshness checks. |
| IMPL-11 | Preserve recoverable history without hidden retries. | Save candidates, review inputs, findings, responses, check results and attempt usage. A known workflow ID can retrieve them after restart. Failed or interrupted work remains visible; uncertain launch is not silently declared free, completed or automatically replayed. |
| IMPL-12 | Return a useful final handoff and keep commit decisions with the user. | Report changes, requirement coverage, exact reviewed candidate, checks, remaining concerns, attempts used, outcome and links to evidence. Distinguish ready, unresolved, limit, stale, canceled, failed and explicitly overridden outcomes. No commit, push, pull/merge request, merge or deployment starts automatically. |
| IMPL-13 | Include justified cleanup without expanding the feature. | During planning, identify duplicated or unused code made obsolete by this change, prove its callers are covered and include its removal with verification. Preserve active features and user data. Broad legacy retirement is a separate decision. |
| IMPL-14 | Preserve the existing installation and completed stages. | Existing requirements/planning commands, saved records, customized skills and unrelated configuration remain usable. The new native workflow works through the installed integration; older active dashboard/native callers retain their supported behavior. |

The requirement column states the proposed capability. The acceptance column describes observable evidence to challenge and refine during requirements review; it is not proof that the behavior is already implemented.

## Recommended defaults for review

These recommendations carry forward the established planning policies where appropriate. They are not already-approved decisions for this new stage.

| Topic | Recommended first-release default |
|---|---|
| Authorization | An explicit request such as “Implement this agreed plan and run the bounded Claude review loop” authorizes in-scope edits, checks and routine fixes. Do not request approval again for each routine round. Respect an explicit stop or a materially changed scope. |
| Entry and override | Start from current ready requirements and an applicable plan recorded as agreed. An overridden or disputed plan is not automatic entry. Any exceptional user direction remains explicit and separate from agent agreement. |
| Review allowance | Three **started Claude code-review calls**, including the initial review, failures and cancellations. This is a separate allowance from planning. Duplicate delivery and known preflight rejection are free; uncertain launch retains its reservation. |
| Time and retries | Retain the existing 15-minute Claude invocation limit and output bounds. No separate whole-stage budget or automatic no-progress detector in this slice. Provider failure, cancellation or interruption requires explicit retry/resume. A finite user-approved extension adds allowance without resetting history. |
| Local repair allowance | The Claude-call cap does not bound debugging before review. Proposed default: after three consecutive unsuccessful local repair-and-check cycles, return the blocking failure and request direction. Preserve this count across interruption; successful required verification ends the failure streak. Evaluate this simple limit separately from a heuristic no-progress detector. |
| Plan deviations | Local refactoring, additional focused tests and a defect fix that preserves the agreed behavior/design can remain in the loop. New behavior, changed public contracts, new dependencies, migrations or material architecture changes require the appropriate requirements/plan review. Record the classification with evidence. |
| Expected implementation changes | Capture the agreed plan's starting evidence, then track the intended code changes as implementation candidates. Expected in-scope edits do not by themselves require replanning. Unplanned relevant changes and unknown impact must not be silently treated as expected. |
| Freshness | Review the exact source, diff, requirements, plan and check evidence supplied. If any relevant input changes, refresh affected evidence. Reuse a conclusion only with recorded reasoning that covers changed paths, dependencies, configuration and verification assumptions. |
| Verification gate | Required acceptance checks must pass on applicable final evidence before an unqualified ready result. An unavailable check or pre-existing failure is reported as a limitation/blocker; an explicit human exception is recorded separately. Model agreement alone is insufficient. |
| Check execution | Use native Codex execution for project checks and record the evidence. The first slice need not add a general remote build service or a second managed implementation runner. Keep review snapshots unchanged by check side effects. |
| Handoff | Return control for manual inspection and the user's commit decision. Later user edits may be reviewed under the same retained history and remaining allowance after an explicit continuation request. |

The review should resolve these defaults together. In particular, a plan must remain traceable after its intended implementation edits, while unrelated changes must not inherit its approval. Do not solve that distinction by disabling freshness checks or requiring every planned edit to go through planning again.

## Acceptance scenarios

1. **A straightforward change succeeds:** the user authorizes an agreed plan, Codex implements it, required checks pass, Claude reviews the exact candidate, and both endorsements lead to a final handoff with no Git publication.
2. **Claude finds a real defect:** Codex records the finding, fixes it, reruns affected checks and supplies the new candidate. Agreement is possible only after Claude verifies that input; the finding's history remains available.
3. **Codex rejects a suggestion:** the rationale and evidence are retained. A remaining material objection from either agent prevents agent agreement; a human override is distinctly labeled.
4. **The workspace starts dirty or has no Git:** the baseline preserves existing files and edits, task changes are identifiable, and unavailable history is stated. No cleanup/reset is performed merely to begin.
5. **The user edits during review or checks change files:** results remain attached to what they actually observed. Relevant changes trigger renewed verification/review, and conflicting user edits are not overwritten.
6. **Implementation reveals a scope/design issue:** work stops at the affected boundary, the question goes to requirements or planning as appropriate, and updated inputs retain implementation history and spent code-review allowance.
7. **A required check fails or cannot run:** its actual result and cause are visible. Local repair/check attempts respect their selected finite allowance. The workflow can return an incomplete candidate for inspection but cannot call it fully verified.
8. **The limit is reached:** no additional review starts automatically. The user receives current changes, checks, findings, responses and options to continue, revise or take over.
9. **The user stops, Claude fails or the service restarts:** files and evidence survive, managed cancellation is reported honestly, and there is no automatic paid retry or duplicate implementation replay.
10. **A request is delivered twice or a second client resumes it:** the same submission cannot spend twice, stale updates cannot overwrite newer evidence, and a second stage cannot silently reset this task's allowance.
11. **The user takes over after the handoff:** their edits are preserved and make prior conclusions stale where relevant. An explicitly requested follow-up reviews the new candidate with retained history.
12. **Cleanup removes an obsolete helper:** the plan identifies the affected callers and replacement, relevant tests pass and existing supported features remain available. Unrelated legacy deletion is excluded.

Use deterministic tests for transitions, identity, changed inputs, allowance, duplicate handling, cancellation and recovery. Then exercise the installed integration on an explicitly authorized disposable project using actual Codex implementation, executed checks and a real Claude code review. Record actual versions, candidate identities and outcomes; distinguish simulated findings from live provider findings. During the exercise, only the disposable project's authorized implementation may change, and Claude's review must leave that candidate unchanged. A live first-round pass does not establish that a live multi-round defect/fix exchange was tested.

## Outside this ticket

General standalone “ask Claude” consultation, a coordinator spanning every stage, task search across chats, new dashboards, GitLab posting, automatic Git operations, deployment, automatic history deletion, a general remote execution service, and broad removal of legacy features. This slice may reuse their infrastructure without adding their product behavior.

## Use with the installed skills

First run requirements review. The ticket text is the input; passing only its path is not enough for an independent Claude assessment.

```text
$engineering-requirements

Read docs/tickets/implementation-review-loop.md
as my ticket and include its full contents in the review input.
Use docs/codex-workflow-roadmap.md
as background, limited to native implementation, code review and final handoff.
Review with Claude using the repository evidence. Evaluate the recommended
defaults and bring me unresolved decisions with a recommendation for each.
Keep scoped cleanup in the requirements. Do not plan or implement yet.
```

After clarifications are reconciled and the returned gate is `READY TO PLAN`, use the actual requirements review ID:

```text
$engineering-plan

Use requirements review <READY_TO_PLAN_REVIEW_ID> to draft the implementation
plan for the native implementation and Claude code-review workflow.
Include justified removal of code made obsolete by this change, with caller
checks and verification. Review the plan with Claude and continue within
the existing allowance. Return the plan, evidence and unresolved decisions.
Do not implement yet.
```

The current skills prepare and review this feature's requirements and development plan. They do not mean the implementation/code-review workflow described by this ticket already exists. Authorizing its build is a later instruction after the plan is returned.
