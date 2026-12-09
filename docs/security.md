# Security model

The intended deployment is one engineer on a trusted local machine. The Codex workflow and dashboard support macOS and Windows with WSL2. Models, tickets, comments, repository files, and CLI output are untrusted inputs. The application and authenticated human controls define authority.

## Report a vulnerability

Send suspected vulnerabilities to the maintainer through GitHub’s private reporting form. Include the affected version or commit, your platform, what you observed, and the potential impact. Remove credentials, personal data, and private project content from any excerpts you share. [Report a vulnerability privately](https://github.com/jasonmichels/ai-developer-flow/security/advisories/new)

## Browser and local state

- The CLI binds only to an explicit loopback IP. The web handler also checks the request host to resist DNS rebinding.
- A random owner-only login-token file creates an authenticated browser session. The token is not placed in URLs, server output, or configuration examples.
- Sessions use HttpOnly, SameSite=Strict cookies and expire after 12 hours. The local HTTP deployment does not claim TLS protection; the cookie is Secure when served over TLS.
- State-changing forms require an authenticated session, matching CSRF value, and same-origin request. Login has its own CSRF protection.
- Templates escape untrusted text; CSP, frame denial, content-type protection, and no-store response headers constrain browser behavior. Task output is evidence, not executable HTML.
- Data directories and token/database files use private modes. SQLite is not encrypted. A process with the user's filesystem privileges can still read or alter local state.

## Approval boundaries

Scope and plan approvals require human dashboard actions against current artifact hashes. Model responses cannot approve either. Explicit per-requirement inclusion/exclusion decisions preserve proposed scope; a `HOLD` cannot be bypassed by simply selecting Approve. Changing requirements invalidates dependent authority.

No runtime route automatically pushes, merges, deploys, creates an MR, or performs destructive migration approval. GitLab posting must be enabled and separately approved against the current preview. A durable operation claim prevents an automatic duplicate after an uncertain network result.

The MR draft in the results view is escaped copyable text, not an external operation. Log retention is also explicit: `prune` previews eligible completed-task logs and requires `-confirm` to delete them. It retains approval/event history and final evidence metadata; it is not an automatic cleanup schedule or secure-erasure guarantee.

Configured check commands are a human trust decision. An executable allowlist is a coarse restriction; `go test`, package scripts, and build tools can run repository code. Only register repositories and commands you intend to execute. Live checks run in disposable source copies with no provider credential environment/files or network access. They do not receive write access to either the published task worktree or the active user checkout.

## Process and filesystem isolation

The default isolated runner uses argument arrays, explicit working directories, timeouts, cancellation, bounded output, and an environment allowlist. Installed help is checked for required flags. Unsupported provider versions or missing OS isolation stop the run; the application does not substitute an unrestricted command.

On macOS, `/usr/bin/sandbox-exec` applies a Seatbelt profile to the CLI process and its descendants. Read-only roles can read the selected snapshot and necessary system/tool resources, and write only scratch state. Implementation/check roles additionally write their per-run staging copy. No provider or child gets a write grant for the published task worktree. Git metadata and agent/runtime configuration are excluded from allowed writes. Source copies omit Git/agent configuration, sensitive paths, and ignored files and reject unsafe filesystem entries; read-only file permissions are additional protection, not the sole enforcement mechanism.

On WSL2, Bubblewrap mounts the selected workspace read-only for reviews and writable for implementation or repairs in a disposable stage. Provider processes receive private temporary storage, separate process and network namespaces, and a loopback relay to the host's provider proxy through one Unix socket. Verification commands run in a separate staging copy with the selected toolchain and no provider proxy or credentials. A seccomp filter restricts socket families. Windows drive mounts, WSL interop files, and the rest of the user's home stay outside the sandbox. Codex gets its own login file within a private profile. For a subscription login, the host reads the default Claude credential file and passes its access token in memory to the reviewer. The refresh token stays on the host. Native Codex edits and checks use the Codex client's own permissions.

The host captures a bounded regular-file change set from a successful implementation stage, checks the candidate and original-worktree manifests, and publishes through `os.Root`-scoped operations under the task writer lock. The captured bytes are independent of later stage writes. Checks publish nothing: modifications to existing staged source are failures and generated output is discarded. Publication is not a filesystem transaction; inspect the task worktree after an interruption or I/O error.

Provider CLI controls disable unrelated hooks, configuration, and connectors and limit review tools. Automated Codex uses its probed app-server `externalSandbox` protocol under the operating system's isolation policy. Interactive host approval requests stop execution for a decision.

Credential environment variables and file read exceptions are separated by the selected provider. The provider process still needs its own authentication material, and its shell tools share the same process permissions. Native OS authentication-service exceptions remain; this is not a complete credential-isolation boundary.

Outbound connections are limited to an ephemeral loopback proxy. It permits CONNECT only to configured TLS hosts for that provider, rejects private/loopback upstream addresses, and validates a bounded TLS ClientHello whose SNI must exactly match the selected destination. Missing/malformed SNI and encrypted ClientHello are rejected. Encrypted HTTP contents are not inspected. Selected task context is sent to the model provider by design, so these restrictions do not establish a complete exfiltration boundary or protect against a malicious installed CLI. Use trusted provider installations and account permissions appropriate to the task. Secrets embedded in arbitrary repository text cannot always be recognized.

On macOS, cancellation kills the managed process group on a best-effort basis. A deliberately detached `setsid` descendant can temporarily outlive a run with its inherited grants for staging and scratch paths. The host closes the provider proxy when the run ends. The application does not set general CPU or memory limits.

## Git boundaries

Native implementation uses the coding tool's normal permissions in the persistent task worktree. The app's automated-run sandbox does not cover an independently opened Codex desktop or Claude terminal. A durable pause prevents the app from writing concurrently, but native sessions must be stopped explicitly before returning control. The app revalidates worktree identity, approvals, base and candidate, then runs fresh checks and independent review. Recorded reviews and final verification now bind to candidate hashes; older records without those bindings require renewal before final acceptance.

Native preparation writes a separate saved steering conversation through the provider's supported protocol. It does not rewrite session databases or start a model turn. The Codex metadata process disables hooks and checks the effective setting; native MCP settings remain active. Candidate/identity checks run after metadata preparation, including failure paths. The saved context and native session are subject to the user's native profile storage and retention settings.

The native loopback API requires the owner token as a bearer credential, rejects browser Origin/Fetch metadata, and accepts only takeover, prepare, return and final-context actions. Browser approvals remain on cookie/CSRF protected routes. The CLI reads an existing private token file and refuses non-loopback destinations, proxies and redirects. It cannot approve scope, plans, final acceptance, or external operations.

Registration and task setup reject uncommitted/untracked work. The application never resets, stashes, or cleans that work. Each task records its base commit and uses a dedicated branch and worktree. Locks serialize writers. A moved base, changed candidate after checks, or changes outside the approved plan stop for revalidation.

An external editor or unrelated process can still modify files; hashes and freshness checks detect this rather than claiming exclusive control over the whole machine. Task worktrees retain uncommitted candidate changes for human inspection.

## Secrets and external sources

GitLab settings store an environment-variable name, not its value. Tokens are sent only to the exact configured instance origin; redirects are rejected. Token-shaped content and recognized secret environment values are redacted in captured output and persisted task evidence. Redaction is defense in depth and is not perfect detection of every secret format.

GitLab descriptions and notes are size/page bounded. Cross-origin sources, credential-bearing URLs, malformed responses, and uncertain writes fail explicitly. External links and attachments are not fetched automatically. API errors avoid copying arbitrary response bodies into user-visible logs.

The fixture demo uses trusted local source and an intentionally narrower fixed check command. It labels all agent outputs and simulated decisions. It must not be used to execute untrusted fixture source or as evidence that a real provider sandbox/authentication flow has passed.

## Native conversation implementation

The `impl_*` tools coordinate evidence; they do not execute native Codex edits/checks or globally intercept other tools and editors. Owner tokens, source preconditions, revisions and before/after observations support conflict detection and attribution. Codex must revalidate write preconditions at the native boundary. This protocol cannot prevent every race with an external editor; unknown attribution blocks readiness.

Native check transcripts are agent-reported evidence, not independently executed host attestation. Their applicability is bound to source, command/method, cwd and recorded assumptions. Managed Claude code review uses the existing read-only sandbox and immutable evidence bundle. Its first input excludes the implementer's self-verdict. Source files, tickets and tool output remain untrusted evidence.

`impl_cancel` stops the stage and managed reviewer. Native commands need their own cancellation controls and an honest confirmed/unsupported/unknown outcome; the companion cannot promise global native process control. Interrupted or uncertain work is retained without automatic replay. No native conversation tool commits, pushes, creates an MR, merges or deploys. See the [workflow guide](implementation-workflow.md).

## Connected workflow and consultation

Task discovery returns local summaries scoped to the selected project or explicit broader search. The selected task's status tools provide its detailed evidence. Coordination metadata records actual user direction for the bound requirements input and target. The implementation stage still checks its exact agreement and applicable instruction before native work.

Consultation sends the question and chosen evidence to the same restricted Claude runner with a separate allowance. Keep credentials and unrelated task content out of supplied context. The response is advisory and identifies its captured inputs, including limits on applying advice to older source. See the [connected workflow guide](engineering-workflow.md).

## Reporting a problem

Cancel the affected task, stop the server if isolation is in doubt, retain the relevant task/run IDs and redacted artifacts, and inspect the candidate worktree before retry. Do not publish provider credentials, the login token, or an unreviewed database backup with a report. See the [runbook](runbook.md) for restart, uncertain GitLab operations, backup, and cleanup.

## Normal-profile paired reviews

A user can explicitly enable Claude Code and Antigravity together for a trusted project. The native Codex requirements, plan and code reviews for that project launch both vendor programs in the actual directory, using the normal user environment and vendor permissions. The default isolated runner described above continues to serve other projects and entry points. The paired runner does not filter tools, replace the home directory, supply credentials, force a network proxy, or approve vendor permission requests. An installed vendor can read or change anything the user's configuration and OS allow, including files outside the project. Enable this only for projects whose data may be sent to both services. The companion does not commit or publish as part of review. The pre- and post-review comparison covers captured files. It cannot detect edits reverted between samples or establish changes to ignored or external files, services, agent settings or workflow databases. A reviewer with the same operating-system user can alter the companion’s metadata. Review instructions do not enforce a security boundary. See [paired review setup](engineering-workflow.md#ask-claude-code-and-gemini-neon-high-together).
