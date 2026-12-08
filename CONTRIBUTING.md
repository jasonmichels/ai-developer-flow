# Contributing

For a suspected security vulnerability, follow the [private reporting instructions](docs/security.md#report-a-vulnerability).

## Report a bug or request a feature

Search for an existing report or open a new one in [GitHub Issues](https://github.com/jasonmichels/ai-developer-flow/issues).

- For a bug, include your platform, the steps to reproduce it, what you expected, and what happened.
- For a feature request, describe what you are trying to do and where the current workflow falls short.

Keep credentials, private ticket text, and source from other projects out of public reports.

## Submit a pull request

Create a branch in your fork. If you are changing a workflow skill, edit its source under [skills/](skills/).

For Go changes, use the Go version specified in [go.mod](go.mod) or newer. From the repository root, build the CLI and run the same checks as CI.

```sh
go build -o bin/engineer ./cmd/engineer
go test -race ./...
go vet ./...
```

The default suite runs without provider credentials. For a change to setup, path handling, or review isolation, include the platform you tested. On Windows, run the checks inside Ubuntu WSL2. For macOS-specific behavior, test on macOS. The [setup guide](docs/engineering-workflow.md) covers both environments.

Open a pull request against `main`. Describe what changed, why, and how you tested it. Link the issue if there is one.
