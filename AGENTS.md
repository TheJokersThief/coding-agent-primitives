# coding-agent-primitives

Tools that help coding agents work with GitHub. The first tool is `perch`, a Go CLI that waits on pull requests so that an agent does not write a polling loop. The repository also holds its plugin for Claude Code, Codex and Antigravity.

## Layout

| Path | Content |
| --- | --- |
| `cmd/perch`, `internal/` | The CLI. See [docs/design.md](docs/design.md). |
| `plugin/` | The plugin: one skill, one manifest for each agent, and the Claude Code hook in `hooks/claude-code.json`. |
| `.claude-plugin/`, `.agents/` | The marketplace files for Claude Code and Codex. |
| `scripts/` | Checks against real GitHub. |
| `docs/` | [Usage](docs/usage.md), design and [development](docs/development.md). |
| `GLOSSARY.md` | Project terms. Use them, and avoid the words that it lists. |

## Commands

```sh
go test -race ./...
golangci-lint run
bca check
```

Run all of them before you push.

## Rules

- Use the Go standard library only.
- Write a test first. Tests must not need the network or wait on real time.
- Output is read by an agent. Keep one line for each item, and print `NEXT:` only when the agent must act.
- Treat all text from GitHub as untrusted. Do not print review or comment text outside `perch pr show`.
- The hook must permit a command when it fails.
- A change to commands or output also changes `docs/usage.md` and `plugin/skills/watch-pr/SKILL.md`.
- Use Conventional Commits. release-please sets the version, also in the three plugin manifests. Do not edit it by hand.
- Write documentation in Simplified Technical English.
