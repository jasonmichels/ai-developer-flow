# Validation evidence

Results below describe specific executed checks. They do not imply that simulated agents are live providers or that every current execution path has been exercised against a provider account.

## Live dashboard on WSL2

The free-shipping example completed through the authenticated dashboard on WSL2 with Codex CLI `0.173.0-alpha.4.1` and Claude Code `2.1.332`. Codex reviewed the requirements and drafted the plan. The test operator approved the shipping-only scope and plan, prepared a native Codex chat in a temporary profile, and returned a deliberately incomplete candidate. The offline Go test reported that a $100 order still cost $10 to ship. Claude identified that defect and flagged the comment change as outside the one-line plan.

The operator took back the fixture worktree, restored the comment, fixed the comparison, and returned it through the dashboard. The check passed, Claude reviewed and verified the corrected candidate, and the dashboard refreshed the native handoff and recorded final acceptance. A separate `TestLiveStagingPublication` run exercised the automated writable Codex role on a fresh copy of the same fixture, including the failing check, staged edit, host publication, and passing check.

## Native implementation and code review

The native implementation tests cover exact planning-contract entry and continuity, complete transition-based change attribution, native-operation ownership, immutable candidates and bundles, required-check applicability, external input fingerprints, repair limits, cancellation, retained findings and three-call review accounting. Reviewer fixtures are simulated and do not claim Claude execution. MCP integration tests preserve the existing twelve tools and exercise all ten implementation routes; setup tests cover upgrades and customization conflicts. Shared artifact writing and snapshot comparison replace duplicated bodies while retaining their existing callers.

The command results for the installed two-round exercise belong in the implementation handoff. Its plan ID and input fingerprint are shown here as placeholders (`<plan-id>` and `<input-sha256>`). Private source snapshots, native transcripts and reviewer outputs are retained outside the repository. A live result must include the real installed executable/tool identities, actual first finding and second-round closure, exact candidate hashes and unchanged application/installation evidence. This document does not substitute deterministic tests for those live obligations.

## Native requirements review in Codex

The installed MCP server completed a Claude Code review of an isolated greeting fixture. Codex wrote its independent assessment and reconciled Claude's two concerns to reach `READY TO PLAN`. The fixture source stayed unchanged, and the snapshot excluded its `.env` file. The review stopped at requirements readiness. The original exercise artifacts are retained locally.

## Native plan review in Codex

On November 13, 2026, the planning implementation and scoped process-helper cleanup passed:

- `go test -race ./...` across all packages, including the existing dashboard/workflow paths. After the final launch-boundary and captured-rubric fixes, the affected planning, planning MCP, runner, native bridge and CLI packages passed another race-enabled run.
- Deterministic planning tests for ready-only eligibility, exact-input endorsement, persistent material findings, both agents' objections, human override, allowance and explicit extension, duplicate delivery, cross-client cancellation, cancellation during preflight, provider failure, restart uncertainty, source/requirements drift, unrelated-change reasoning, input bounds, snapshot tampering and captured-rubric upgrades/tampering.
- Combined MCP routing and installer/embedded-skill compatibility checks. Shared process-group cancellation and launch-accounting tests passed. No dependencies were added; four duplicate runner/native-bridge process files were replaced by the shared helper package.
- `go build -o bin/engineer ./cmd/engineer` and `engineer setup --user`. The installed server retains its existing identity and requirements data/configuration while adding seven planning tools and the planning skills. `engineer mcp --check` reported an authenticated Claude installation and both skill hashes without calling a model.

The full suite needed normal local-process/loopback access for existing isolation tests; it ran with that permission and a writable temporary Go cache. Tests were not weakened to work around the sandbox.

The installed planning exercise used Claude Code `2.1.323` against the previously reconciled isolated greeting fixture. Codex authored the plan in the current conversation, Claude endorsed that exact input with no material findings, and Codex reconciled the result to `agreed`. One of three allowed calls was used; duplicate delivery did not launch a second call. The provider exited successfully after about 23.7 seconds under the production read-only macOS Seatbelt boundary. The original exercise artifacts are retained locally.

The installed stdio MCP server exposed all twelve requirements/planning tools. Native Codex skill discovery outside this repository found all four personal requirements/planning skills without starting a model turn. Complete fixture hashes and the application candidate manifest matched before and after the exercise; documentation and saved evidence were updated afterward. No fixture code or proposed fixture checks were executed. This verifies one live planning round, not a live multi-round dispute or the later implementation/code-review loop.

## Final local validation

On 2026-11-12, after the final staging, approval, cancellation, and network fixes:

| Check | Result |
| --- | --- |
| `go test -race ./...` | Passed across every package; workflow package completed in 54.903 seconds. Opt-in provider tests are skipped in this default run. |
| `go vet ./...` | Passed. |
| `go build -o bin/engineer ./cmd/engineer` | Passed; local executable built. |
| Both demo role directions | Reached `READY_FOR_HUMAN_REVIEW` with simulated agents/decisions, real Git isolation, failed seeded checks, a reviewed fix, and passing final checks. |
| Native Chrome UI | Actual token sign-in, queue, task navigation and review history checked at desktop width and a 390-pixel mobile viewport. |
| Installed provider checks | Codex `0.167.0-alpha.4.1` authenticated; Claude Code `2.1.311` installed but not authenticated. GitLab token/project not configured for a live test. |

The browser check exposed and corrected two login problems: a referrer policy suppressed form origins, and implicit favicon requests rotated the login CSRF cookie. Regression tests now cover ordinary same-origin forms, opaque-origin rejection, implicit favicon loading, and concurrent login tabs.

The independent code review produced regression tests for new/preverified findings, severity downgrades, omitted findings, empty reviewer output, unredacted decision rationale, repeated writers after metadata actions, canceled/failed check evidence, stale scope execution, and final-candidate freshness. Cancellation concurrency tests passed three consecutive race-enabled runs.

Runtime regressions cover cross-provider environment/file credential separation, exact CONNECT-to-TLS-SNI matching, denied direct/other-provider networking, reviewer write/read restrictions, path/root substitution, source permission preservation, stale manifests, and production checks with a detached late writer. The latter verifies that canonical source stays unchanged; it does **not** claim complete macOS descendant reaping or resource containment.

The temporary browser-preview server was stopped after verification. Run the documented `serve` command to open a fresh local session.

## Real canonical requirements intake

On 2026-11-12, this opt-in integration test passed in 56.40 seconds:

```sh
ENGINEER_LIVE_INTAKE=1 go test -run '^TestLiveCanonicalRequirementsIntake$' -v -count=1 -timeout 4m ./internal/workflow
```

The test used real Codex CLI `0.167.0-alpha.4.1` and the preserved canonical requirements-review skill on a new disposable shipping repository. One provider run produced seven validated requirements, a `PARTIALLY READY` gate, and task state `AWAITING_SCOPE_APPROVAL`.

Assertions confirmed no scope or plan approvals, implementation worktree, or executed check commands; original fixture file hashes and HEAD were unchanged, and its checkout remained clean. The run was not simulated.

This result preceded the later writable-stage hardening. It exercised the read-only intake path; it does not validate live writable-stage publication, a complete live Codex ↔ Claude implementation/review loop, or GitLab writes.

## Real Codex implementation through staging

This opt-in test passed in 22.88 seconds:

```sh
ENGINEER_LIVE_STAGING=1 go test -run '^TestLiveStagingPublication$' -v -count=1 -timeout 3m ./internal/workflow
```

The test supplied a hardcoded, preauthorized disposable fixture operation directly to the live adapter; it did not manufacture task approvals.

Real Codex returned provider completion with actual process exit `0`. The production staged Go check failed on the seeded inclusive-threshold defect before implementation, then passed after the host published only the requested `shipping.go` comparison change. HEAD, Git metadata, and unrelated source/runtime files remained unchanged. No scope or plan approval records were created.

Separate live read and write adapter smokes passed through the restricted provider proxy (14.57 and 7.07 seconds respectively, actual process exit `0`, provider completion true). Subsequent deterministic staging tests cover root-handle pinning and permission-preserving publication on the final code.

## Canonical skill preservation

The supplied ZIP's exact skill and template bytes were preserved. Embedded-file tests check these SHA-256 values:

| File | SHA-256 |
| --- | --- |
| `skills/requirements-review/SKILL.md` | `ba60667a33d4881ce65584b06e1e227f9ec5a7d84e8919505a2dc242e4c6b170` |
| `skills/requirements-review/references/review-template.md` | `5a45cf76aa8d5d6b4b2d9d55d2816e5b751cca94b36ae42b588cc0b248e19999` |

All five workflow skills passed the supplied skill-creator validator. These checks establish file preservation and structural validity; they do not prove every future model decision will follow the instructions.

## Evidence boundaries

The deterministic full-workflow demo executes real Git worktree operations and actual Go tests, while its agents and human decisions are explicitly simulated. Production provider credentials are not needed for that demo. Normal test runs skip the opt-in live intake test.

The intentionally defective source fixture fails at `ShippingCost(100)` before its comparison is corrected. A temporary corrected copy passes the threshold test. This seeded failure is expected and is excluded from the main module's normal `go test ./...` by the fixture's nested module.

No full live reciprocal Codex ↔ Claude workflow or external GitLab mutation is claimed. Claude needs interactive sign-in, and a real GitLab instance/project/token must be selected before those checks can run.

## Dashboard clarity and visual review

The November 12 UI refinement adds a dark navy/cyan design, readable mobile navigation and scope cards, an evidence-based stage tracker, state-specific next actions, queue search/filtering, and a progressive verification-command editor. Approval contracts remain enforced by the existing workflow engine.

Native Chrome checks covered sign-in, desktop queue and task views, search/filter empty states, the 390-pixel mobile layout, scope evidence, final progress, colored code diffs, connection-loss feedback, and command-editor switching. A carriage-return argument remained in advanced JSON without alteration; returning to a single ordinary check correctly disabled its Remove button. Preview data was isolated and explicitly simulated.

Added regression tests cover action availability, held/stale approvals, accurate provider outcomes, final verification progress, preserving rejected form inputs, HTML escaping, and avoiding provider probes on repository form errors. `go test -race ./...` passed after the behavior changes; final presentation/copy changes also passed the web package tests and binary build. `go vet ./internal/web` and JavaScript syntax checks passed. These are local UI checks; no new live provider or GitLab run was performed for this refinement.


## Mission control interaction redesign

The second November 12 UI pass replaces the table-centered queue with an interactive seven-stage mission map, mission selection and evidence inspector, connected task journey, and searchable keyboard launcher. Each stage count, agent role, approval, check result, review, and verification summary derives from recorded state. Simulated work stays labeled.

Native Chrome checks covered desktop and 390-pixel layouts, stage filtering and inspector changes, Cmd-K search with arrow/Enter navigation, mobile launcher scrolling, and direct navigation to plan evidence. A controlled update to the isolated simulated preview database appeared in place while the composer retained its text, focus, and stage filter. The preview database title was restored after this check. Explicit card selection uses the same focus/scroll behavior on desktop and mobile so its inspector is brought into view.

Independent static review found and corrected the validation-page refresh URL, hash-filter reset, connection indicator replacement, and focused-composer scroll offset. Additional helper tests cover stale evidence, phase-aware provider activity, stopping points, distinct summary counts, and authenticated navigation lookup. `go test -race ./...`, `go vet ./...`, both JavaScript syntax checks, and the local binary build passed. Local preview used simulated data; no live model work or external GitLab write was initiated.

## Native planning, implementation and review handoff

The November 12 native-workflow pass makes new dashboard tasks pause for human-led native implementation after scope/plan approval. Returning the candidate forces fresh checks, independent review, fixes and final verification. A final context refresh reuses the native steering session for the human's commit decision. Existing automatic tasks and demos keep their original routing.

Validation passed on the final implementation:

- `go test -race ./...` (workflow package 104.895s), plus a final web race run after the stale-evidence presentation regression.
- Independent final workflow race run, including substituted-worktree acceptance protection: 109.039s.
- `go vet ./...`, final workflow/model vet, both JavaScript syntax checks, and `go build -o bin/engineer ./cmd/engineer`.
- Native CLI help and fixture HTTP tests cover token handling, loopback/proxy/redirect restrictions, bounded status, stopped-session notes, handoff IDs and the absence of approval actions.
- Native ownership tests cover cancellation cleanup, restart, changed bases/approvals, out-of-plan files, worktree substitution, unchanged-byte return, renewed proof, retained history and reviewer receipt of the human note.
- Native final-context tests reject legacy unbound proof and detect candidate changes during native metadata operations; non-mutating preparation failures retain existing evidence. Approved scope/plan content is never silently truncated.

The installed Codex app-server passed opt-in nativebridge integration checks using temporary isolated native state. A named thread and injected handoff persisted across fresh app-server processes without `turn/start` or any model generation. A process-only hooks override was verified effective while the native config file remained unchanged. No normal native session database was rewritten. Claude command/session preparation was fixture-tested without authentication or a provider invocation.

Native Chrome visual checks inspected the implementation handoff, return-for-review form, final Codex handoff, and context-copy feedback. Screenshots are retained locally under `output/native-workflow/`. Their manifest labels the read-only fixture preview. Browser zoom was restored and the preview server stopped. Fixture links were not used to open a real desktop chat, so desktop rendering of an actual prepared thread is not claimed as an end-to-end check.

Native context is persisted for the next model turn, but injected items may not appear as visible chat turns before generation. An already loaded desktop chat may retain older in-memory context; the UI supplies a prompt to read the refreshed canonical file. Native conversations are not continuously mirrored into the dashboard. Full live Codex/Claude reciprocal review still awaits Claude sign-in; no new provider generation or GitLab write was performed for this pass.
