# Usage

To install `perch` and its plugin, see the [README](../README.md).

## Commands

| Command | Result |
| --- | --- |
| `perch pr watch [pr...]` | Prints a line for each change until the watch ends. |
| `perch pr status [pr...]` | Prints the snapshot of each pull request. |
| `perch pr show <item> --pr N` | Prints the text of a review or comment. `<item>` is `review/ID` or `comment/ID`. |
| `perch pr reset [pr...]` | Forgets what the watch reported. |
| `perch update [--check]` | Installs the latest release. `--check` only compares. |
| `perch hook pretooluse` | Judges a tool call. The Claude Code plugin uses it. |
| `perch --version` | Prints the version. |

`[pr]` is a URL, a number or a branch. Without it, `perch` uses the current branch. `-R owner/repo` selects a repository and needs `[pr]`. All the pull requests of one command must be in one repository.

## Flags

| Flag | Commands | Result |
| --- | --- | --- |
| `--stack` | watch, status, reset | Also the open pull requests below and above. |
| `--until checks` | watch | Ends when all checks are complete. This is the default. |
| `--until review` | watch | Ends on a new review by a trusted person who is not you and not the author. |
| `--until merged` | watch | Ends on a merge. |
| `--deadline 29m` | watch | When one run ends. |
| `--all-authors` | watch | Also reports authors that are not trusted. |
| `--bot-comments` | watch | Also reports conversation comments of bots. |
| `--bots-count` | watch | A bot review also ends `--until review`. |
| `--session ID` | watch, reset | Uses the saved state of this agent session. See [State](#state). |

A merge, a close or a merge conflict ends the watch for each `--until` value.

## Use with Monitor

Run `watch` with the Monitor tool and `timeout_ms` 1800000. A run ends after 29 minutes, before Monitor stops it, and prints the command that starts the next run. After two quiet runs, `perch` tells the agent to stop and to tell the user.

An agent without a Monitor tool, such as Codex or Antigravity, runs `watch` as a background task and reads the output later. This is not tested.

## Output lines

Each line starts with a tag. A line about one pull request has `pr=N`.

| Tag | Meaning |
| --- | --- |
| `[snapshot]` | The state at the start of a run. |
| `[push]` | A new head commit. |
| `[ci_failed]` | One check failed. |
| `[ci_complete]` | All checks have a result. |
| `[no_checks]` | No check appeared in 5 minutes. |
| `[review]` | A new review. `show=` gives the command that prints its text. |
| `[comment]` | A new conversation comment. |
| `[more]` | More reviews and comments wait. The next read prints them. |
| `[state]` | The pull request is a draft, is ready or is open again. |
| `[conflict]` | The pull request has a merge conflict. |
| `[merged]`, `[closed]` | The pull request is merged or closed. |
| `[update]` | A newer release exists, or the result of `update --check`. |
| `[updated]`, `[plugin]` | What an update installed. |
| `[polling]` | Event streams are not available. |
| `[end]` | The watch of one pull request ended. `reason=` says why. |
| `[reset]` | `reset` removed the saved state. |
| `[warn]` | A problem that does not stop the run. |
| `[error]` | A problem that stops the watch of the pull request. |

A `NEXT:` line appears only when the agent must act.

Example:

```
[snapshot] pr=https://github.com/o/r/pull/12 state=open ci=0/3 failed=0 review=none merge=clean others=0
[ci_failed] pr=12 check="lint" sha=abc1234 url=https://github.com/o/r/actions/runs/1
[ci_complete] pr=12 passed=2 failed=1 skipped=0
[end] pr=12 reason=checks_complete
NEXT: fix the failed checks, push, then run with Monitor (timeout_ms 1800000), or, only without a Monitor tool, as a background task: perch pr watch https://github.com/o/r/pull/12
```

`others=` counts the reviews and comments of authors that are not trusted.

## Updates

`perch update` downloads the latest release for this computer, checks its SHA-256 against `checksums.txt`, and replaces the binary that runs. Then, if `claude` is on your `PATH`, it updates the plugin. Restart open Claude Code sessions after that. It does not update the plugin for Codex or Antigravity: see the [README](../README.md). The checksum finds a damaged download. It does not prove who made the release.

`perch pr watch` looks for a newer release at most one time a day. It prints `[update] current= latest=`.

| Variable | Result |
| --- | --- |
| `PERCH_AUTO_UPDATE=1` | A watch that finds a newer release installs it, and the plugin. Off by default. The watch that runs continues with the old version. |
| `PERCH_NO_UPDATE_CHECK=1` | No daily check, and no automatic update. |

In Claude Code, you can set a variable in the `env` block of `settings.json`.

## Errors and exit codes

| Exit code | Meaning |
| --- | --- |
| 0 | The watch ended, or the run reached its deadline. |
| 1 | An error. |
| 2 | Incorrect usage. |

| Error code | Cause |
| --- | --- |
| `auth` | `gh` is not logged in. |
| `not_found` | The pull request, review or comment does not exist. |
| `gh_missing` | `gh` is not installed. |
| `gh_failed` | Another `gh` failure. A running watch tries again. |
| `already_watching` | A run of this session watches the pull request. The message gives the process ID. |
| `update_failed` | `perch update` could not install the release. The installed `perch` did not change. |
| `state_not_saved` | `perch` cannot write its state directory. |

## Polling

`perch` reads each pull request once a minute when it cannot use event streams. `[polling] reason=` says why.

| Reason | Cause |
| --- | --- |
| `ghes` | The pull request is not on github.com. |
| `old_gh` | `gh` is older than 2.108.0. |
| `no_access` | The account or token cannot use event streams. |
| `subscription_limit` | The account has too many subscriptions. |
| `events_rejected` | GitHub refused the event types. |
| `events_failed` | The stream stopped and did not start again. |

## State

`perch` saves what it reported, for each pull request and agent session, so that a second run shows only new changes. The directory is `perch` in the user cache directory. `PERCH_STATE_DIR` changes it. The session is the value of `--session`, or `CLAUDE_CODE_SESSION_ID` without the flag. An ID has 1 to 128 letters, digits, dots, hyphens or underscores, and does not start with a dot or a hyphen. Use the same ID for each `watch` and `reset` of one session. The `NEXT:` command of a watch repeats the flag. Without an ID, all sessions share the saved state. Then a new session can miss lines that an earlier session reported, and a second watch of one pull request reports `already_watching`. `perch pr reset` forgets the saved state.

## The plugin hook

Only the Claude Code plugin has the hook. The hook denies these commands and names the `perch` command to use:

- `perch pr watch` in a foreground Bash call.
- A loop or a `sleep` around a read of a pull request.
- `gh pr checks --watch`.
- `gh event listen`.

To run such a command on purpose, add the comment `# perch:allow` to it. The hook permits everything if `perch` is missing or cannot read its input.
