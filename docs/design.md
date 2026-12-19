# Design

## The problem

An agent that waits for CI or a review often writes a polling loop. The loop blocks the session and uses tokens. `perch` gives the agent one command that prints a line only when something changes.

## Parts

| Package | Task |
| --- | --- |
| `cmd/perch` | Connects the parts to the process. |
| `internal/cli` | Commands, flags and exit codes. |
| `internal/watch` | The watch loop, saved state and locks. |
| `internal/github` | Calls `gh`: GraphQL state, REST text, event streams and stacks. Has an in-memory fake. |
| `internal/snapshot` | The trust rule and the snapshot line. |
| `internal/hook` | The PreToolUse hook. |
| `internal/safe` | Cleans text that other people control. |
| `internal/update` | Finds, checks and installs a newer release. |
| `internal/clock` | A clock that tests can control. |

`perch` uses only the Go standard library. It calls `gh` for all GitHub access, so it has no token of its own.

## A run

1. `perch` takes a lock for each pull request.
2. It reads the state and prints the snapshot.
3. It compares each read with the saved state and prints the differences.
4. It waits for an event or a timer, then reads again.

An event carries no detail. It only says "read now". `perch` also reads on a timer, because events are not replayed and GitHub sends none for commit statuses.

| Timer | Value |
| --- | --- |
| Poll without events | 1 minute |
| Safety read with events | 5 minutes |
| Wait after a push before a success is final | 1 minute |
| Wait before "no checks" | 5 minutes |
| Failed reads before a warning | 2 minutes |

## Text from other people

Anyone can write on a public pull request, and an agent reads the output of `perch`.

- A watch line has no review or comment text.
- `perch` removes control characters from names and check names, and shortens them.
- Only a trusted author wakes the agent. See the [glossary](../GLOSSARY.md).
- `perch pr show` puts the text between markers that contain a random value. The text cannot close its own block.

## Subscriptions

`perch` never deletes an event subscription. Another process can use the same one. GitHub removes a subscription after 24 hours.

## The hook

The hook splits a shell command into simple commands. It does not judge text in quotes, comments or heredocs. It fails open: a fault permits the command.
