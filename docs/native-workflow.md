# Working between the app and your native coding tool

Plan in the dashboard, build with Codex, return for independent review, then decide what to commit in Codex. The app coordinates ownership and keeps approval records, checks, findings, and verification. Your native coding tool remains the place where you can discuss the implementation and steer development directly.

1. **Shape and approve the work in the app.** Create a task, review its requirements, approve the exact scope, and approve its implementation plan. New dashboard tasks then prepare an isolated task worktree and wait for you. They do not automatically begin implementation.
2. **Build in the native workspace.** Open the task's **Native workspace** tab. Prepare the handoff, then open the saved Codex chat. It receives a context file containing the approved scope, plan, task worktree, and recorded evidence. Ask Codex to read that file before starting, especially when the chat was already open. Use this task worktree for changes, leaving commits until the final decision.
3. **Return the candidate for review.** Stop every native agent turn and any other process editing the task worktree. In the app, explain what changed and select **Return for checks & review**. The app runs fresh checks, sends the candidate to the independent reviewer, handles findings and fixes, and verifies the result against the approved requirements. Native implementation and app automation take turns owning the worktree.
4. **Make the commit decision in the native tool.** When review is ready, inspect the results and choose **Prepare return to Codex** in **Native workspace**. This refreshes the native handoff with the latest checks, findings, fixes, and verification. Open the saved chat, have it read the refreshed context, and decide whether to accept and commit the work. Preparing the handoff does not commit, push, merge, or deploy. Further code changes need another takeover and return for fresh review.

The app also keeps its separate **Accept handoff** action for recording your final acceptance. Opening a native chat or refreshing its context does not grant a scope, plan, or release approval.

You can coordinate this flow from a terminal while the dashboard server is running. Run these examples from the application checkout, replace `TASK_ID`, and use the same `-data` directory as the server. Use absolute paths when running from a task worktree. If `engineer` is installed on your `PATH`, it can replace `./bin/engineer`.

```sh
# Inspect ownership, the context path, and available native commands.
./bin/engineer native -data .local -task TASK_ID

# Prepare an initial handoff after the app has granted native control.
./bin/engineer native -data .local -task TASK_ID -action prepare

# Pause app automation and take over an existing approved task.
./bin/engineer native -data .local -task TASK_ID -action takeover -provider codex

# After closing native sessions, send the candidate back for review.
./bin/engineer native -data .local -task TASK_ID -action return \
  -note 'All native sessions are closed; implemented the approved login flow.'

# After review, refresh the handoff for your native commit discussion.
./bin/engineer native -data .local -task TASK_ID -action finish \
  -note 'All native sessions are closed; prepare the final review context.'
```

Add `-addr 127.0.0.1:PORT` to every native command when the server uses a custom port. The client reads the existing owner-only `auth-token` locally; you do not paste it into commands. It connects to the running server rather than opening another database or starting a second workflow engine. It can coordinate handoffs, but cannot approve scope, plans, or final acceptance.

`takeover` waits up to 45 seconds for the worker to stop before preparing the handoff. If it remains pending, check `-action status`, wait for **You have control**, then use `-action prepare`. The command prints links and terminal commands; it does not launch the coding tool or start a model response. Preparing a handoff is safe to repeat for the current handoff.

Codex normally uses your existing profile and a saved steering chat. If the desktop link cannot find it, copy the terminal resume command shown in the app; the native screen also explains how to continue from the terminal into the desktop app. A chat already loaded in another window may still hold old context, so explicitly ask it to read the shared context file again after each handoff.

Claude Code can use the same handoff pattern for tasks where Claude is the assigned implementer. Its handoff supplies separate first-launch and resume commands. Use the first-launch command once, then the resume command for later visits. The native provider must match the task's assigned implementer so the other provider remains the independent reviewer. New dashboard tasks currently use Codex to implement and Claude to review.

Claude authentication and GitLab setup can wait. Their unavailable capabilities remain visible, and the app cannot complete live reciprocal review until Claude is installed and signed in. Sign in through Claude Code's normal local flow when ready; preparing or viewing a handoff does not sign you in. GitLab is not needed for local native development.

Keep these boundaries in mind:

- **The steering chat is separate from automated review conversations.** The context file carries recorded requirements and evidence between them. Native chat messages are not automatically mirrored into the dashboard, and automated reviewer chats are not the saved steering chat. Summarize important decisions in your return note; scope changes still need app approval.
- **Native permissions apply.** Codex or Claude Code uses its own configuration and permission prompts. The app's sandbox for automated workers does not sandbox an independently opened desktop or terminal session.
- **Ownership depends on your handoff.** The app cannot discover or stop every native process. Close active turns and other editors before returning control; keep the native session idle while app checks, review, and fixes run.
- **Preparation is not a model turn.** Opening the tool and sending a prompt uses the provider normally. The integration uses local native tooling, not the OpenAI Agents SDK, and does not estimate provider cost.

For installation and operation, see the [README](../README.md) and [operator runbook](runbook.md).
