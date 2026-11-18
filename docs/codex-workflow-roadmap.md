# Codex engineering workflow roadmap

Updated November 17, 2026.

I want to do my work inside Codex. I should be able to paste a ticket and my own context, work through the requirements, and then have Codex use Claude as an independent reviewer during planning and implementation. I want routine work to happen automatically, with clear opportunities to stop, ask questions, or change direction. Once I am satisfied, I will handle commits the way I normally do.

The native flow covers requirements, planning, implementation, independent code review, and manual handoff. It also offers one coordinating skill, task discovery across chats, and separate Claude consultation. The capability sections retain the original product intent and acceptance criteria. Operational proposals remain candidates for separate requirements review. Live verification evidence is recorded separately from feature availability.

## What is already built

The current flow accepts original context from any source, captures available project evidence, and keeps the active Codex conversation in charge. Codex applies the shared requirements-review skill, Claude independently reviews the same original context and snapshot, and Codex reconciles the results. Claude's first pass does not receive Codex's conclusions.

The installed feature includes:

- The same canonical `requirements-review` skill and reference template for Codex and local Claude Code across projects.
- The `$engineering-requirements` coordinating skill and five local MCP tools for capture, review, status, reconciliation, and cancellation.
- Read-only evidence snapshots, including dirty Git workspaces, ordinary folders without Git, and context-only reviews.
- Private durable reports, explicit concern dispositions, version checks, cancellation, and interruption handling.
- One Claude review per input revision, a 15-minute invocation limit, bounded output, and no automatic retry of a failed model call.
- A final gate of `READY TO PLAN`, `PARTIALLY READY`, or `HOLD`. Readiness does not itself authorize coding.

See [the current usage guide](requirements-workflow.md) and [the live requirements validation](test-results.md#native-requirements-review-in-codex).

The native planning stage adds `$engineering-plan`, a shared `plan-review` rubric and seven planning tools on the same MCP server. It accepts current reconciled `READY TO PLAN` requirements, keeps the current Codex conversation as author, and binds Claude critiques and both endorsements to exact plan/input versions. Its initial allowance is three started calls, including failures and cancellations; retries and finite extensions require explicit requests. Clarifications preserve the stage and its allowance. The stage returns the plan before application implementation. See the [planning guide](plan-workflow.md) for the selected policies and the [live planning validation](test-results.md#native-plan-review-in-codex) for the successful one-call exercise with unchanged source.

The [implementation workflow](implementation-workflow.md) connects a current exact plan with explicit user authorization, journals native work, and returns a verified candidate or an incomplete handoff. The [connected workflow](engineering-workflow.md) delegates to these stages, remembers the user's stopping point, and can find and resume saved work in another chat. `$ask-claude` provides read-only advice independently of the stage reviews.

The repository also contains an older dashboard workflow with planning, implementation, and review features. Those are possible sources of reusable code; they are **not completed stages of this new Codex flow**. The original platform specification describes that older direction and must not override the requirements here.

## Product requirements that carry through every stage

| ID | Stated requirement | What success looks like |
|---|---|---|
| FLOW-1 | Stay in Codex for the working conversation. | I can start, steer, inspect, and finish the workflow in Codex without visiting a separate app. |
| FLOW-2 | Use Codex for implementation and Claude as a sounding board and reviewer. | Codex authors plans and code; Claude supplies critiques that Codex evaluates. |
| FLOW-3 | Accept work and context from any source. | Pasted text works without GitLab. An agent may use its available integrations when relevant and authorized. |
| FLOW-4 | Complement the native coding tools. | The companion supplies review coordination and evidence without rebuilding an editor or replacing the current Codex conversation with a hidden implementer. |
| FLOW-5 | Automate routine work while allowing intervention. | I can stop, clarify, redirect, or take over, and see what is still unresolved. |
| FLOW-6 | Keep review loops finite. | Each loop reaches an explicit result or stops at its configured limit. |
| FLOW-7 | Keep commit decisions with me. | The workflow returns control before committing, pushing, merging, or deploying. |

The ambition is senior-engineer-level judgment: challenge unclear requirements, inspect the existing system, choose a proportionate approach, catch mistakes, and explain tradeoffs. That ambition needs observable evidence. Agreement between two models alone is not an acceptance test.

## Capabilities and original acceptance criteria

### 1. Codex plan with Claude review — implemented

**Stated requirements**

- Codex drafts an implementation plan from the reconciled requirements and relevant repository evidence.
- Codex sends the plan to Claude for critique.
- Codex considers Claude's suggestions, revises the plan where appropriate, and explains disagreements.
- The agents repeat the review until they agree on a satisfactory plan or reach a maximum limit.

**Proposed acceptance criteria**

- The plan identifies the intended behavior changes, affected areas, significant risks, and how each requirement will be verified.
- A revised plan is actually reviewed by Claude before it is described as agreed. Approval of an earlier version cannot approve later edits.
- The result distinguishes an agreed plan, unresolved decisions, a reached limit, cancellation, and provider failure.
- Suggestions about style or preference are distinguished from issues that materially affect requirements, correctness, security, compatibility, or verification.
- Each consequential finding has a recorded response. Rejecting a suggestion with evidence is allowed; disagreement is not silently converted into consensus.

**Standalone planning boundary:** return the plan before application code changes. The connected workflow can enter implementation once its separate authorization and agreement requirements are met.

The original requirements input is [Plan review with Claude](tickets/plan-review-loop.md). The selected first release uses ready-only entry, three started calls with the existing 15-minute invocation bound, exact-version agreement without material objections from either agent, explicit input-change reasoning, and no automatic no-progress detector. A separate whole-stage time/usage budget is deferred. The [planning guide](plan-workflow.md) describes usage; this section retains the original capability and acceptance intent.

### 2. Native Codex implementation — implemented

**Stated requirements**

- Once there is an agreed plan and appropriate user authorization, Codex implements the code in its normal working environment.
- I can work with Codex directly during development.
- The companion remains complementary to Codex; it does not run a hidden replacement Codex implementation session.

**Proposed acceptance criteria**

- The implementation remains linked to the requirements and plan that justified it.
- Existing uncommitted work is preserved. The workflow records a baseline so task changes can be distinguished from unrelated edits.
- Codex uses the project's existing checks and reports what ran, what passed or failed, and what was unavailable.
- A newly discovered requirement or material design change is surfaced and routed back to the appropriate review stage.
- Implementation does not require a clean checkout, an automatic commit, or a dashboard handoff merely to begin.

Routine in-scope fixes stay within implementation and code review. Changes to behavior or scope return to requirements. Material design changes return to planning.

### 3. Claude code review and Codex revisions — implemented

**Stated requirements**

- Claude reviews the implementation against the requirements.
- Claude returns suggestions to Codex.
- Codex decides which suggestions to implement, then asks Claude to review again.
- The loop continues until both agents consider the changes satisfactory or reach a maximum limit.

**Proposed acceptance criteria**

- Claude receives the requirements, current plan, exact candidate changes, relevant source, and available check results. Its first code critique is independent of Codex's self-assessment.
- Findings explain the affected behavior and supporting evidence. Optional improvements are distinguishable from material defects.
- Findings keep stable identities across rounds. A fix is verified against new evidence; an omitted finding is not automatically resolved.
- Codex records whether each material finding was fixed, rejected with evidence, or left unresolved.
- Code changes invalidate review and check evidence that no longer applies. The final report refers to the exact candidate reviewed.
- No review or check silently overwrites live user edits. Advice about an older candidate is identified before being applied to newer work.
- A reached limit or remaining material disagreement is returned to the user with reasons and options, without claiming agreement.

### 4. Manual takeover and a final evidence summary — implemented

**Stated requirements**

- After the automated cycle, I take over in Codex and ask my own questions about the changes.
- I can direct further changes using Codex normally.
- I decide how to commit when satisfied.

**Proposed acceptance criteria**

- Codex presents what changed, why it satisfies the requirements, checks that ran, review conclusions, and unresolved risks or decisions.
- I can inspect the reports and disagreements without reconstructing the whole agent exchange.
- If I change the code after review, the workflow makes the prior result's limits clear and can review the new candidate.
- The handoff never commits, pushes, opens a merge request, merges, or deploys automatically. A later explicit request for those actions remains separate.

### 5. Ask Claude from Codex at any time — implemented

**Stated requirements**

- I can ask Codex to verify a question, decision, or change with Claude.
- Claude's answer returns to Codex, where I can discuss it and decide what to do.
- This remains useful after I take over manually; I should not need a dashboard or terminal handoff.

Example requests:

- “Ask Claude whether this covers the failure case.”
- “Have Claude challenge this design before we continue.”
- “Check my concern about this change with Claude.”

**Proposed acceptance criteria**

- A consultation works with a current workflow record or with a standalone question and supplied context.
- Claude receives the specific question and relevant evidence, with unavailable context stated explicitly.
- Codex separates Claude's response from its own conclusion and records consequential disagreements.
- A consultation is read-only unless I separately ask Codex to make a change.
- One started call is the default. An explicit follow-up can continue the same inquiry. A longer discussion needs an explicit finite allowance.

### 6. Start and resume connected work — implemented

`$engineering-workflow` connects the existing stages and can find saved tasks by project across Codex chats. An explicit request can authorize implementation up front or later, with a chosen stopping point or pause. Implementation still requires ready requirements and current exact plan agreement. Resume reuses the saved stage and checks freshness, ownership, and applicable user direction before advancing.

## Reliability and usability proposals

These proposals support the stated flow. The timing column records which are included and which are separate follow-ups.

| Proposal | Benefit | Suggested timing |
|---|---|---|
| Define agreement against the same latest artifact and no unresolved material concerns. | Prevents stale or superficial approval. | Included in planning and implementation. |
| Bind requirements, plans, code candidates, checks, and reviews to their versions. | Makes it clear which conclusions remain valid after changes. | Included in the native stages. |
| Show stage, round count, limits, elapsed time, and next action in Codex. | Makes automatic work understandable and interruptible. | Stage status exposes allowances and available run timing. |
| Stop repeated disputes or lack of progress. | Avoids wasting rounds on unchanged arguments. | Deferred for planning v1, which uses its finite cap; reconsider for later loops. |
| Preserve failures and require explicit retry or continuation. | Prevents hidden repeated usage or duplicate work. | Included in the native flow. |
| Find and resume saved work without remembering its ID. | Makes returning from another Codex chat easier. | Included through workflow discovery and the coordinator. |
| Show measured usage when the provider supplies reliable data. | Helps choose budgets without invented estimates. | Separate follow-up; billing estimates must not be presented as actual charges. |
| Provide review-history retention and cleanup controls. | Keeps stored source copies and reports manageable. | Separate follow-up with explicit deletion behavior. |
| Improve native login refresh and custom-profile support. | Reduces interruptions from expired credentials or nondefault Claude profiles. | Separate follow-up; preserve the current isolation boundary. |
| Add one top-level coordinating skill for the completed flow. | Lets one request connect requirements, planning, implementation, and review. | Included as `$engineering-workflow`. |

Reuse the local Go MCP integration, structured Claude runner, snapshots, and durable evidence storage where they fit. Specific future tool names, schemas, or skill names are implementation choices to evaluate during planning, not fixed requirements in this roadmap.

## Selected policies and open follow-ups

| Topic | Current policy | Further work |
|---|---|---|
| Code review limits | Three started code-review calls and three unsuccessful local repair cycles by default, with explicit finite extensions. | Monitor usage before revisiting. |
| Whole-stage time or usage limits | Claude calls have a 15-minute cap and each stage retains its own allowance. | Revisit stage-level budgets if observed usage justifies them. |
| Human checkpoints | Explicit implementation authorization can be given up front or later. Codex honors a requested stop or pause and surfaces consequential decisions. | The connected workflow records the user's direction. |
| Agreement and override | Planning and implementation require both exact-input endorsements and resolution of material objections. Overrides remain distinct. | Preserve these gates across continuation and revisions. |
| Replanning threshold | Changed behavior or scope returns to requirements. Material design changes return to planning. | Routine in-scope repairs stay within implementation. |
| Consultation depth | One started call by default. User-requested follow-ups and finite grants stay separate from stage allowances. | Use the consultation's saved record across interruptions. |
| History and cleanup | Local task discovery uses saved lineage. The native evidence is retained. | Design a separate cleanup policy with a preview of the affected evidence. |

The operational follow-ups require their own scope decisions.

## Delivery order and follow-ups

1. **Plan review with Claude (implemented):** versioned plans, bounded critique/revision, clear results, and a stop before coding. Keep actual live-validation evidence distinct from capability checks.
2. **Native implementation and code review (implemented):** continue from an authorized plan, capture the candidate, run relevant checks, and bound the critique/fix loop.
3. **Ad hoc Claude consultation and connected flow (implemented):** a separate second opinion, top-level coordination, and discovery and continuation across chats.
4. **Operational follow-ups:** provider usage and budget controls, native evidence retention, Claude login and profile support, and decisions on retirement of legacy surfaces.

Manual takeover and the evidence handoff belong with the implementation/code-review stage, not at the end of optional polish.

## Directions that no longer define this build

- Mandatory trips between a custom app and Codex.
- A required GitLab connection or GitLab-specific ticket intake.
- Rebuilding Codex's editor or development environment.
- Mirroring every native Codex or Claude conversation into another app.
- Requiring the OpenAI Agents API to run the workflow.
- Automatically committing, pushing, merging, or deploying.
- Treating futuristic dashboard design as a prerequisite for native review coordination.

The old dashboard and GitLab code do not need to be deleted to build the next stage. Their retirement is a separate compatibility decision. A further Claude approval of the final merged requirements is also an optional enhancement, not an unfinished requirement of the accepted first build.

## Original planning intake prompt

This historical prompt started the now-implemented planning slice:

```text
$engineering-requirements

Read docs/tickets/plan-review-loop.md as the ticket.
Use docs/codex-workflow-roadmap.md for background and scope boundaries.
Review only the plan-review stage. Treat suggested defaults as proposals,
ask me about decisions that change the requirements, and do not implement yet.
```

The [native implementation and code review slice](tickets/implementation-review-loop.md) now has a native journal, candidate and check evidence, and bounded independent Claude review. Its accepted requirements and exact plan govern implementation; see the [implementation guide](implementation-workflow.md) for the current tools and policies. This is a separate slice from the earlier planning ticket. Deterministic checks, installation and actual live-exercise results are reported separately in the implementation handoff; tool availability alone is not proof of live validation.
