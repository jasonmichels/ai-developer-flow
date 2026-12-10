---
name: engineering-implementation
description: Implement a current agreed plan in this Codex conversation with recorded native edits and checks, bounded independent Claude code review, and an evidence-backed manual handoff. Use after ready requirements, plan agreement, and an explicit implementation request.
---

# Implement an agreed plan with Claude review

Keep this conversation as the implementer. Use the `developeragent_requirements` server's `impl_*` tools to coordinate evidence and review; use native Codex tools for project edits and checks. The companion does not run a replacement Codex implementation session. An implementation request authorizes routine in-scope rounds within the retained allowance. It does not authorize commits, pushes, pull/merge requests, merges or deployment.

The legacy fields `codex_findings` and `codex_endorsed` hold the lead's findings and endorsement. Set `author` to `codex` for a new lead finding in this chat. Preserve each saved finding's `author` and ID. Attribute the saved lead endorsement to `endorsed_by`. Historical lead positions from before host attribution belong to `codex`.

## Enter and preserve the baseline

1. Identify the current reconciled `READY TO PLAN` requirements and exact agent-agreed plan from this conversation. Read their complete scope and verification mapping. Quote the actual implementation instruction in `impl_begin`, with the exact requirements/plan/input identities and required check mapping. Reuse a stable request ID for duplicate delivery. Disputed, overridden, stale or incomplete inputs cannot enter. A context-only plan needs a target-associated requirements revision and a newly source-reviewed agreement first.
2. Read the returned contract, original baseline, captured review rubric, omissions, limits and any active operation. Preserve existing edits and untracked files. Never reset, stash or clean the project to get a convenient diff. Do not substitute a Git diff for the captured baseline in an ordinary folder.
3. Keep the verification contract complete: map each agreed acceptance obligation to a stable check ID, command and working directory or a valid explicit manual method, and its relevant source/configuration/environment assumptions. Declare each check’s `input_scope`: `source` for captured-source inputs, `files` with explicit `input_files` for known local inputs outside the captured source, or `unavailable` when applicability cannot be established. The host fingerprints declared regular nonsecret local files without copying their bodies into review evidence. Required checks with unsupported network, service or environment applicability remain unavailable and cannot claim a pass. Undefined required verification returns to planning. Adding focused checks is allowed; weakening or deleting a required check needs a new applicable agreed plan.

## Journal native work

Read the tool schemas for the exact operation fields; the service returns source identities and operation IDs.

- Before every automated write, read the affected files and submit `impl_intent` with their current expected hashes/absence, declared paths and owner token. Immediately revalidate those preconditions in the native tool, using conditional patches where supported. A conflict stops the affected write. The protocol does not intercept every external editor race.
- Execute only the intended native operation. Complete it through `impl_record` with actual output/check evidence and expected post-state. The host recaptures source. Do not create a retroactive intent for an unrecorded edit or claim an operation occurred merely because it was requested.
- Before and after native checks, record the check identity, actual command/cwd, native tool/session reference when available, outcome/exit/duration, bounded output and source identities. Check output is evidence reported from native execution, not independently executed or attested by the companion. Do not include credential/environment dumps or raw secret-bearing arguments. Preserve failed, canceled, unavailable and unexecuted results.
- Check side effects create new source observations/candidates. Reverify affected conclusions; never run checks in an immutable review bundle. A pre-existing failure needs observed baseline evidence, otherwise its origin is unknown. An unavailable prerequisite stops automatic repair immediately.
- Following an initial required failure, begin a repair-cycle intent before repairing or diagnostically rerunning. Link its edits/checks to that cycle. Three consecutive unsuccessful cycles stop automatic repair. A different failure or a passing subset cannot reset the count; only all currently applicable required checks passing can. Preserve incomplete cycles through interruption. Do not label a repair as a new ordinary edit to evade the limit.

Use `impl_update` to capture the complete candidate, change classifications, responses and any focused check additions. Every baseline-to-candidate and latest-observation change needs content-based accounting: completed journal operations, actual user/manual evidence, justified unrelated change, or unknown. Prior activity on the same path does not account for later unjournaled bytes. Unknown or materially disputed attribution blocks readiness and affected writes. Include dependency, configuration and check-input effects in relevance reasoning.

Disclose informational limits in `limitations`, with evidence explaining why acceptance and review remain supported. For example, unavailable Git history or excluded unrelated configuration can be informational when the captured baseline and required evidence are sufficient. Put missing material evidence, unsupported required acceptance claims, or material inputs that cannot fit supported capture bounds in `blocking_limitations`; these prevent review and readiness. Both classifications remain in the exact review input, and Claude may challenge an informational classification. Unknown attribution and required-check failures remain independent blockers. Do not hide or relabel a material gap to obtain review or a ready result; restore the evidence or resolve the affected requirements/plan, then capture a new candidate.

Routine refactoring, focused tests and fixes preserving the agreed behavior/design stay in scope. New behavior/scope returns to requirements; material design changes return to planning. Record the classification with evidence. Claude may challenge it; material disagreement or unknown impact returns to the user. `impl_rebind` attaches newly eligible same-lineage inputs while retaining the original baseline, findings, checks, usage and grants. It is not permission to expand scope.

## Review and fix within the allowance

1. Submit the exact captured candidate with `impl_review`. Its first Claude input includes objective requirements, plan, source/diff, coverage and checks, and excludes your self-verdict. Use `impl_status` with `wait_seconds: 20` to await completion; keep the user informed.
2. Read the entire critique and prior-finding ledger. Respond to each material finding as fixed, rejected with evidence or unresolved. A claimed fix is not reviewer-verified resolution. Preserve stable IDs; omission, changed wording, unilateral downgrade or your rejection cannot close Claude's objection. Preserve your own material objections independently.
3. Journal in-scope fixes and actual verification, capture the changed candidate/responses, and request the next review automatically within the retained allowance. Any change to captured bytes or review inputs requires review of that exact input. Reuse check evidence only when its complete assumptions still apply and the recorded reasoning establishes that.
4. Call `impl_reconcile` with the exact latest input hash, finding responses, your independent endorsement and the complete handoff. Both exact-input endorsements, no unresolved material concern, complete change accounting and all required applicable verification are needed for unqualified ready. A successful third call can be ready; a final unverified fix cannot.

Use [the handoff template](references/handoff-template.md) when returning the result. State all simultaneous blockers even when the service supplies one primary next action. Model agreement is not proof of correctness.

## Stops, continuation and failure

- The default code-review allowance is three **started** Claude calls, separate from planning, with 15 minutes and bounded output per call. Failed and canceled started calls count. Duplicates and known preflight rejection do not; uncertain launch retains its reservation. Revised inputs, new clients and restarts never reset usage.
- On a user stop, call `impl_cancel` immediately, stop scheduling native actions/reviews, and use native controls to stop known command sessions where supported. Record confirmed, unsupported or unknown native cancellation separately from managed Claude cancellation. Retain files and completed evidence; never promise global process control.
- Failed, canceled or interrupted work requires an actual explicit request through `impl_continue`. Recheck source/contract/active native operations before continuing. A finite explicit grant is needed for more review calls or repair cycles after a limit; replaying a grant must not add it twice. Do not invent a user instruction or silently retry a paid call.
- On revision conflict, read current status and reconcile ownership/source rather than overwrite newer state. If a native action may have run, inspect and record its actual outcome; do not replay it automatically.
- Human exceptions must quote actual direction and remain visibly overridden/incomplete, never agent agreement or fully verified. They cannot replace the agreed-plan entry rule.
- If tools, authentication or the configured review mode are unavailable, retain the candidate and explain the exact limitation. Installation uses `engineer setup --user`; preserve customized files and unrelated configuration. Do not simulate an independent review.

Return changes, requirement coverage, exact reviewed identity, actual checks, findings/history, attempts and evidence links for manual inspection. Subsequent user edits require explicit continuation and fresh applicable evidence. Leave Git publication decisions with the user.

## Paired project reviews

In an enabled project, Claude performs the formal review. A new Codex-led attempt asks Neon High for a separate advisory. A new Antigravity-led attempt asks Codex.

After the formal review starts, use `advisory_status` with stage `implementation`, the stage record ID and the accepted attempt number. Label the advisory with the returned `provider` and the `actual_model` when available, including when another chat started the attempt. On older Codex installations exposing only `neon_status`, use that lookup. Status never starts a review or spends a Claude attempt. Report pending, completed, skipped, failed, canceled or interrupted advisories separately from Claude. A pending advisory can finish independently and cannot block or approve a transition. Unconfigured or historical records with no advisory need no notice.

In an enabled project both reviewer CLIs use the actual checkout with the user's ordinary permissions. Distinguish saved evidence from live observations and report any source change or unverified coverage. A reviewer may have access beyond the captured files.
