# Implementation and code review in Codex

After requirements are ready and Codex and Claude agree on an exact plan, an explicit request such as “implement the plan” starts native implementation in the current conversation. Codex edits and checks the project with its normal tools. The local companion records the contract, baseline, native work and evidence, and coordinates independent read-only Claude code review. The result is a candidate and evidence for manual inspection.

Use the [connected workflow](engineering-workflow.md) to give that instruction up front or find and resume a saved task. After handoff, `$ask-claude` can answer a question about the saved candidate or your subsequent edits.

## Start

Use the same installation as planning. Follow the [Windows and Ubuntu WSL2 setup](engineering-workflow.md#install-on-windows-with-ubuntu-wsl2) or the [macOS setup](engineering-workflow.md#install-on-a-new-mac).

Setup adds `engineering-implementation` for Codex and identical `code-review` rubrics for Codex and local Claude Code. It preserves the existing server name, requirements/planning tools and records, unrelated configuration and customized skills. Conflicting unowned or modified installation files stop setup before writes. Reopen the conversation or app if newly installed tools are not visible. The capability check reports the captured rubric hashes and makes no model call; authentication status does not prove a live request will succeed.

In the conversation containing the current agreed plan, request:

```text
$engineering-implementation
Implement the agreed plan and review the candidate with Claude.
Continue routine in-scope fixes within the allowance and return the evidence.
```

The implementation entry records your actual instruction, current reconciled `READY TO PLAN` requirements, exact agent-agreed plan and complete verification mapping. A disputed, overridden, stale or incomplete plan cannot enter. A context-only plan needs a requirements revision associated with the actual target and a new source-reviewed plan agreement. Git, a clean checkout, GitLab, a dashboard and an OpenAI API key are not required. Existing edits and untracked files are preserved in the baseline; nobody resets, stashes or cleans the project to obtain a convenient diff.

## Native work and its evidence

Before an automated edit or check, Codex records an owner-bound intent against the current source hash and exact file preconditions. It revalidates those preconditions at the native write boundary, then records the actual tool/session, outcome and resulting state. A revision or ownership conflict requires fresh status and inspection rather than replaying a possibly executed action.

The companion does **not** intercept every native tool call or lock out other editors. A recorded intent is not execution. Native checks are agent-reported execution evidence, not an independent host attestation. Each check records its actual command/cwd or manual method, exit and duration where applicable, bounded output, source identity and relevant assumptions. Each CheckSpec explicitly declares `input_scope`: `source` for captured-source inputs, `files` plus `input_files` for known non-source local inputs, or `unavailable` when applicability is unsupported. The host fingerprints permitted regular nonsecret local files without adding their bodies to review evidence. Unsupported network, service or environment applicability remains unavailable and cannot support a required pass. Missing credentials, packages or other prerequisites remain unavailable; a planned command is never a pass. Do not put credential dumps or secret-bearing arguments into evidence.

Every baseline-to-candidate change and later observation needs content-based attribution to recorded work, an actual manual/user change, a justified unrelated change, or unknown. A prior edit to a path does not account for every later edit on that path. Coverage includes additions, deletions, modes and reversions. Unknown or materially disputed attribution blocks readiness and affected writes. Check side effects produce a new observation/candidate and can invalidate earlier conclusions.

`impl_update` distinguishes informational disclosures in `limitations` from material gaps in `blocking_limitations`. An informational disclosure explains why the available evidence still supports acceptance and review; absent Git history or excluded unrelated configuration may qualify. Missing material source, unsupported required acceptance claims, or necessary evidence exceeding supported bounds belong in `blocking_limitations` and prevent review and readiness. Both lists are captured in the exact input, so Claude can challenge a claimed informational limitation. Unknown attribution and failed or unavailable required checks remain separate blockers. A material gap must be resolved with evidence or the appropriate requirements/plan change; changing its label does not justify proceeding.

The agreed plan maps every acceptance obligation to required check IDs, commands or explicit manual methods and applicability assumptions. Undefined verification returns to planning. Stronger focused checks may be added; deleting or weakening required verification requires an applicable newly agreed plan. Pre-existing failures need observed baseline evidence. A missing prerequisite stops automatic repair immediately.

After an initial required failure, Codex records a repair cycle before fixing or diagnostically rerunning. The default limit is **three consecutive unsuccessful cycles**. A different failure or passing subset does not reset it; all currently applicable required checks must pass. Failed, interrupted and incomplete cycles remain in history. A new client, restart or revised candidate does not create a fresh allowance.

## Independent review and completion

Claude receives an immutable bundle containing the exact requirements and plan, baseline and candidate source, change accounting, diff, check evidence and captured `code-review` rubric. Its first critique excludes Codex's self-verdict. The managed reviewer uses the existing read-only sandbox and cannot edit the project or execute repository checks.

Codex assesses every material finding as fixed, rejected with evidence or unresolved. Stable finding identities and authorship survive later candidates. A claimed fix, omitted finding, renamed issue or unilateral severity downgrade cannot close Claude's objection; Claude must verify closure against the current evidence. Codex's own material objections remain independent. Optional preferences remain distinct from defects.

Routine in-scope fixes, focused tests and refactoring can continue within the allowance. New behavior or scope returns to requirements; a material agreed-design change returns to planning. The implementation stage can rebind to newly eligible inputs in the same lineage while preserving its original baseline, operations, findings, allowances and repair history. Unknown impact or a material classification dispute goes to the user.

An unqualified ready result needs both agents' endorsements of the exact current input, no unresolved material objection from either, complete change accounting and passing applicable required verification. Source, evidence or rubric changes require review of their new identity. A successful third review can be ready; a final unreviewed fix cannot. The handoff includes requirement coverage, actual checks, candidate/diff identities, complete findings, usage, limitations and evidence links. All simultaneous blockers remain visible. A human exception is recorded as overridden or incomplete, never consensus or fully verified.

## Limits, stopping and recovery

Code review begins with **three started Claude calls**, separately from the planning allowance. Started failed or canceled calls count. Each call is bounded to 15 minutes and bounded output. Known preflight rejection and duplicate delivery do not consume calls; uncertain launch keeps its reservation. There is no additional whole-stage deadline or monetary estimate.

| Captured evidence | Limit |
| --- | ---: |
| Each source tree (baseline, candidate, and distinct contract source) | 256 MiB |
| Generated review documents combined, including the diff | 64 MiB |
| Unified diff display | 32 MiB |

The sealed bundle's `evidence-map.md` points to the requirements, plan, source identities, operation journal and check results. The compact journal references captured source hashes and recorded check evidence. Large diffs live in the bundle and remain available through its `diff.md`. If rendering hits its size or time limit or a file cannot be rendered as text, the diff lists the affected paths and before/after identities for comparison in the bundled source trees. The evidence listing and complete captured source remain available for review.

Ask Codex to stop to durably stop the stage and cancel its managed Claude review. Codex must separately stop known native command sessions through their native controls, then record confirmed, unsupported or unknown cancellation. Stopping the conversation alone does not prove managed Claude stopped; canceling Claude does not prove native tools stopped. Files and completed evidence remain available.

Failures, cancellations, interruptions and uncertain launches never trigger an automatic retry. An actual explicit retry/resume instruction uses the remaining allowance. More review attempts or repair cycles need a finite explicit grant, recorded without resetting prior usage. Duplicate grants cannot add allowance twice. After a restart, inspect the retained source and any uncertain native activity before authorizing continuation. The service does not replay native actions.

## Tools and storage

The existing `developeragent_requirements` server keeps its five requirements and seven planning tools and adds:

| Tool | Purpose |
|---|---|
| `impl_begin` | Bind eligible requirements, exact plan agreement, user instruction, verification contract and baseline. |
| `impl_intent` | Reserve an owner-bound edit, check or repair cycle against exact preconditions. |
| `impl_record` | Record the reserved operation's actual native result and observed source state. |
| `impl_update` | Capture a complete candidate, classifications, informational/blocking limitations, check additions and finding responses. |
| `impl_review` | Start one bounded read-only Claude review of that immutable input. |
| `impl_status` | Inspect durable evidence, blockers, findings and allowances; wait up to 20 seconds for review. |
| `impl_reconcile` | Record Codex's exact-input endorsement and derive readiness or an honest incomplete outcome. |
| `impl_rebind` | Attach newly agreed same-lineage inputs without resetting baseline or history. |
| `impl_continue` | Record an explicit resume/retry instruction or finite additional allowance. |
| `impl_cancel` | Durably stop the stage and cancel its managed Claude work. |

Mutations except cancellation use a stable `request_id`; the same ID and payload can be redelivered without repeating the action. A different payload under that ID conflicts. Existing-stage mutations also require the latest `expected_revision`. Cancellation only needs the stage ID so it does not depend on a prior revision read. Tool schemas define exact fields; native operations record the same `owner` and `operation_id` returned by intent.

Implementation records live under `<existing --data directory>/implementation`, normally `~/.local/share/developeragent/requirements/implementation`. Requirements and planning databases remain where they were. Artifacts retain content-addressed names and private directory/file permissions. There is no automatic evidence cleanup. Selected task/source/check context is sent to Claude under the existing [security model](security.md); privacy protections cannot recognize every arbitrary embedded secret.

## Validation boundary

Automated tests exercise state, evidence, allowance, concurrency, compatibility and failure handling. Tests with simulated reviewers do not prove live provider behavior. A live installed exercise must record actual tool calls, source identities, checks, review findings and their follow-up, and distinguish unavailable behavior from completed verification. The [validation record](test-results.md) records executed evidence separately.

The handoff leaves commit, push, PR/MR creation, merge and deployment decisions with you. The older dashboard/native-task and automatic workflows remain available separately; this additive conversation workflow does not retire them.
