# How Claude Code Monitor, plugins and hooks behave

Research date: 2026-12-18. Claude Code version for local probes: 2.1.353, macOS.

## How to read this file

Each fact has one of these marks:

- **[D]**: stated in the official documentation.
- **[T]**: stated in the tool definition that Claude Code gives to the model for `Monitor`.
- **[P]**: observed in a local probe. It is not documented and can change.
- **[I]**: an inference or a design recommendation from this research.
- **Unverified**: no source and no probe.

## 1. Monitor tool

### Input

- `command` (shell script) or `ws` (WebSocket). One call cannot use both. [D: tools][T]
- `description` shows in each notification. [T]
- `timeout_ms`: see "Deadline". [T]

### Output and notifications

- Each stdout line is an event. The end of the process ends the watch. [T]
- Lines that arrive within 200 ms go into one notification. [T]
- stderr goes to an output file. It does not make a notification. [T][P]
- The last line arrives even without a newline. [P]
- Claude Code cut a long line after 500 characters and added `...(truncated)`. [P]
- Claude Code cut a notification of many lines after approximately 3,000 characters. The probe printed 100 lines of 100 characters; approximately 30 arrived. The other lines did not arrive in a later notification. [P]
- A monitor that makes too many events is stopped automatically. [T] The threshold (events per time) is **unverified**. The documentation pages that we read do not give a number.

### Deadline

- Default: 5 minutes. Maximum: 30 minutes. [D: tools]
- The maximum is 10 minutes in a `-p` run with a single prompt. [D: tools]
- The tool schema accepts `timeout_ms` up to 3,600,000, but Claude Code caps it at 1,800,000. [T]
- At the deadline, Claude Code stops the process and sends one notice. Claude can start the watch again. [D: tools][T]
- There is no persistent option in the tool definition of this version. [T]

### Exit

- The exit code is reported. [T] An exit code of 3 showed as `script failed (exit 3)`. Exit code 0 showed as `stream ended`. [P]
- `TaskStop` cancels a watch. [D: tools][T]

### Persistence

- A resumed session does **not** restore monitor tasks. [D: sessions]
- A monitor stops when the session ends. [D: tools]
- When a user stops a subagent, its monitors stop. [D: tools]
- What happens to a monitor when a subagent finishes normally is **unverified**.
- What happens to a monitor on compaction or `/clear` is **unverified**.

### Availability and permissions

- Monitor uses the same permission rules as Bash. A `Bash` deny rule removes the tool. [D: tools]
- In auto mode, Claude Code ignores broad `Monitor` allow rules. The classifier reviews the command. [D: tools]
- On Windows, Monitor needs Git Bash. [D: tools]
- On Amazon Bedrock, Claude Platform on AWS, Google Cloud Agent Platform, Microsoft Foundry, or with telemetry or nonessential traffic disabled, Monitor needs version 2.1.310 or later. [D: tools]

## 2. Plugins and marketplace

### Layout

A plugin is a directory. [D: create]

| Path in the plugin | Content |
| :- | :- |
| `.claude-plugin/plugin.json` | Manifest |
| `skills/<name>/SKILL.md` | Skills. Command name: `/<plugin>:<name>` |
| `hooks/hooks.json` | Hooks, under a top-level `"hooks"` key |
| `monitors/monitors.json` | Monitors that start automatically (experimental) |
| `bin/` | Executables that go on the Bash tool `PATH` |

Only `plugin.json` goes in `.claude-plugin/` of a plugin. [D: create]

A marketplace is a repository with `.claude-plugin/marketplace.json`. It needs `name`, `owner` and `plugins`. Each plugin entry needs `name` and `source`. A relative `source` starts at the marketplace root and cannot contain `..`. [D: marketplace]

The plugin and the marketplace can be in the same repository. `source` can be `"./"` or a subdirectory. [D: publish][D: marketplace]

### Install and update

- `claude plugin marketplace add <owner>/<repo>`, then `claude plugin install <plugin>@<marketplace>`. [D: publish]
- Auto-update is **off** by default for a third-party marketplace. If `plugin.json` sets `version`, increase it for each release. [D: publish]
- A CLI can tell its users to run the two install commands. The automatic `<claude-code-hint />` prompt works only for plugins in official Anthropic marketplaces. [D: publish][D: hints]

### Paths and binaries

- `${CLAUDE_PLUGIN_ROOT}` is the install directory. It changes on each update. `${CLAUDE_PLUGIN_DATA}` survives updates. Both are substituted in skill content, hook commands and monitor commands. [D: components]
- `bin/` comes after the `PATH` of the user. claude.ai and Cowork do not install a plugin that has `bin/`. [D: components]
- The documentation states the `PATH` change for the Bash and PowerShell tools. That Monitor and hook processes also get it is **unverified**.
- Node.js dependencies are installed automatically. The documentation shows a `SessionStart` hook for other install steps. [D: components] We found no built-in step that downloads a platform binary.

### Recommendation for this repository [I]

- Put the marketplace file at the repository root. Put the plugin in a subdirectory, so that the plugin copy does not contain the Go source.
- Ship skills and a `PreToolUse` hook. Install the binary separately (release download, Homebrew, `go install`), so that it is on the user `PATH`.
- Do not use plugin monitors. They start at session start or at skill invocation with a fixed command, so they cannot take a pull request number. They also do not start with `-p`, and they run outside the sandbox. [D: components][D: manifest]

## 3. PreToolUse hook

### What the hook sees

- Input on stdin: `session_id`, `cwd`, `permission_mode`, `tool_name`, `tool_input`, `tool_use_id`, and `agent_id`/`agent_type` in a subagent. [D: hooks]
- For Bash, `tool_input` has `command`, `description`, `timeout` and `run_in_background`. [D: hooks]
- A `Bash` matcher also runs on Monitor shell commands (version 2.1.314 or later). The hook can deny them. It does not run for a WebSocket watch. [D: hooks]
- With the matcher `Bash|Monitor`, the hook gets the Monitor input, and can also allow or rewrite it. [D: hooks]
- `PreToolUse` also matches other built-in tools and MCP tools by name. [D: hooks]
- It does not run for shell commands that a skill injects while it loads. [D: hooks]

### How to block

Exit 0 and print this JSON. Claude sees the reason. [D: hooks]

```json
{
  "hookSpecificOutput": {
    "hookEventName": "PreToolUse",
    "permissionDecision": "deny",
    "permissionDecisionReason": "Do not poll. Run <cli> watch <pr> under the Monitor tool."
  }
}
```

Exit 2 with a message on stderr also blocks. [D: hooks] `deny` has priority over other hook decisions. [D: hooks]

A hook that crashes or times out does **not** block, unless it sets `"onFailure": "block"` (version 2.1.295 or later). [D: hooks] For this product, keep the default, so that a missing binary does not stop all shell commands. [I]

### Important risk: the hook must not block the watch command

We tried a probe that printed lines in a `while` loop with `sleep`, under Monitor. A hook already on the test machine refused it with `PreToolUse:Monitor hook error`. That hook targets sleep loops. [P]

Therefore: a rule of the form "block `sleep` loops" also blocks the Monitor scripts that the Monitor definition itself shows as examples. Test our hook against Monitor input. [I]

### What the hook can and cannot detect [I]

Reasonable to detect from one command string:

- `while`, `until` or `for` loops that contain `sleep` and a `gh` read of a pull request or run.
- `watch gh ...`, `gh pr checks --watch`, `gh run watch`.
- `sleep N && gh ...` or `sleep N; gh ...`.

Not reliable:

- A loop inside a script file or inside another language.
- Separate `gh` calls in separate tool calls. Detection needs state for each `session_id`, and a threshold.
- A scheduled prompt (`/loop`, `CronCreate`, `ScheduleWakeup`). The Bash matcher does not see it. A separate matcher on the tool name is necessary. [D: scheduled][D: hooks] A `/loop` that the user types is not necessarily a tool call (**unverified**).

The `if` field accepts one permission rule only. Put the detection logic in the hook program. [D: hooks] Use the exec form (`args`) for paths with `${CLAUDE_PLUGIN_ROOT}`. [D: hooks]

### Related: the Stop hook

A `Stop` hook receives `background_tasks`. An entry can have the type `monitor`, with its command. So a hook can find whether a watch is active when a turn ends. [D: hooks]

## 4. Effects on the design [I]

- **Output format:** keep each line below 500 characters. Keep each burst below approximately 3,000 characters. Print a short summary and an identifier, and let the agent read the full text with a separate command.
- **Lifecycle:** every watch ends in 30 minutes or less. The agent must start it again. After a restart or a resume, there is no watch. The CLI must report the current state at start, so that no change is lost between watches.
- **Errors:** print errors that the agent must see on stdout. stderr does not wake the agent.
- **Volume:** filter in the CLI and print few lines. Too many events stop the monitor.
- **Skill:** tell the agent to set `timeout_ms` to 1800000.

## Sources

Official documentation, read on 2026-12-18:

- tools: <https://code.claude.com/docs/en/tools-reference>
- sessions: <https://code.claude.com/docs/en/sessions>
- hooks: <https://code.claude.com/docs/en/hooks>
- create: <https://code.claude.com/docs/en/plugins/create>
- components: <https://code.claude.com/docs/en/plugins/components>
- manifest: <https://code.claude.com/docs/en/plugins/manifest-reference>
- marketplace: <https://code.claude.com/docs/en/plugins/create-marketplace>
- publish: <https://code.claude.com/docs/en/plugins/publish>
- hints: <https://code.claude.com/docs/en/plugins/cli-hints>
- scheduled: <https://code.claude.com/docs/en/scheduled-tasks>

Tool definition: the `Monitor` tool in Claude Code 2.1.353.
