# Native development workflow — requirements review

**Gate: READY TO PLAN / implementation authorized.** The user requested native steering, selected Codex desktop plus Claude Code terminal, and clarified the intended sequence: requirements and planning in this app, implementation with Codex, reciprocal review in this app, then a return to Codex to decide how to commit.

## Outcome and confirmed requirements

| ID | Behavior | Source / evidence | Status | Acceptance |
| --- | --- | --- | --- | --- |
| N1 | Make planning → native implementation → reciprocal review → native commit decision the default for new dashboard tasks. | Stated: user clarification; verified: current `Queued` phase starts unattended implementation. | READY | Plan approval prepares an isolated worktree and pauses for the user; no automatic initial implementation run. |
| N2 | Open the task in Codex desktop; support Claude Code terminal. | Stated: selected native tools; verified: official Codex `/app` implementation and Claude session flags. | READY | Use a durable native steering chat, stable worktree and explicit saved context. No fabricated conversation history. |
| N3 | Retain approved requirements, plan, review findings and evidence across handoffs. | Stated: ensure the implementation was right; verified: immutable artifacts already exist. | READY | Context identifies provenance and approval hashes; native changes return to configured checks, independent peer review and final verification. |
| N4 | Keep human scope/plan gates and commit decisions. | Stated: prior handoff and latest clarification. | READY | Native code control requires current approvals. No native API can approve scope/plan or commit/push/merge. |
| N5 | Avoid simultaneous automated and native editing. | Inferred from reliable steering; verified: current cancellation and revision CAS can support quiescence. | READY | Durable pausing/native-control states; wait for subprocess cleanup before granting control; explicit return after native sessions are idle. |
| N6 | Permit steering from native tools without opening the dashboard for every action. | Stated: user does not want everything through app. | READY | Local authenticated CLI can inspect handoff, take control and return for review; no second engine or database writer. |

## Engineering assessment

Automated agents use disposable working copies and private session state. Those sessions cannot honestly be advertised as native desktop chats. Preserve that isolation and create a separate, labeled steering conversation with the recorded context through supported provider interfaces. Codex app-server can create and seed durable history without generating a model response. Claude's interactive CLI can create a named UUID session when the user launches it. Provider authentication remains the user's existing native configuration.

The app cannot force a separately opened desktop editor to stop writing. It must clearly require the user to stop native turns before returning ownership, validate the worktree and approval bindings, and replace stale checks/final proof with a fresh review cycle. Existing immutable findings and round limits must survive the handoff. Native changes outside the approved plan still require a scope/plan revision.

## Implementation and acceptance mapping

1. Add durable native ownership and native-first task routing, then regression tests for cancellation, restart, stale approvals, fresh review and completion (N1, N3–N5).
2. Add supported Codex history preparation and Claude terminal commands with protocol/quoting tests; leave automated runner permissions intact (N2).
3. Add a focused Native workspace tab, ownership indicators, context and copyable commands, plus a narrowly scoped authenticated CLI API (N2, N6).
4. Refresh final context for returning to the same native steering session. Verify locally and report live provider limitations honestly (N3, N4).

No clarification questions needed. Claude authentication and GitLab setup remain deferred at the user's request; neither blocks local implementation or fixture verification.

## Sources

- [Codex app-server API](https://learn.chatgpt.com/docs/app-server)
- [Continue in desktop with /app](https://learn.chatgpt.com/docs/developer-commands#continue-in-the-desktop-app-with-app)
- [Official desktop opener implementation](https://github.com/openai/codex/blob/main/codex-rs/tui/src/app/history_ui.rs)
- [Claude CLI reference](https://code.claude.com/docs/en/cli-reference)
- [Claude sessions](https://code.claude.com/docs/en/sessions)

The desktop URI and history-injection protocol are verified against official source; visual desktop behavior and actual provider review execution are separate integration checks, not implied by fixture tests.
