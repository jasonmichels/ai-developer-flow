# Contributing

Open an issue for a bug or feature request. For a bug, include your platform, the steps that triggered it, and what you expected to happen. Keep credentials, private ticket text, and source from other projects out of public reports.

For a suspected security vulnerability, follow the [private reporting instructions](docs/security.md#report-a-vulnerability).

To propose a change, create a branch in your fork and open a pull request against `main`. Describe the behavior you changed and how you tested it. Link the issue if there is one.

## Test your change

Use the Go version specified in [go.mod](go.mod) or newer. Run both checks from the repository root.

```sh
go test -race ./...
go vet ./...
```

The default suite runs without provider credentials. For a change to setup, path handling, or review isolation, include the platform you tested. On Windows, run the checks inside Ubuntu WSL2. For macOS-specific behavior, test on macOS. The [setup guide](docs/engineering-workflow.md) covers both environments.
