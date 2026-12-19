# coding-agent-primitives

Tools that help coding agents work with GitHub.

See [docs/](docs/README.md) for usage, design and development.

## perch

`perch` waits on GitHub pull requests for a coding agent. It prints one line for each change (a failed check, a review, a comment, a merge), so the agent does not write a polling loop. It uses GitHub event streams through the `gh` CLI, and reads once each minute when they are not available.

### Install

1. Install the [`gh` CLI](https://cli.github.com) and run `gh auth login`. Event streams need `gh` 2.108.0 or later.
2. Install `perch`:

   ```sh
   go install github.com/TheJokersThief/coding-agent-primitives/cmd/perch@latest
   ```

   Without Go, download an archive for macOS or Linux from the [releases page](https://github.com/TheJokersThief/coding-agent-primitives/releases) and put `perch` on your `PATH`.

3. For Claude Code, install the plugin:

   ```sh
   claude plugin marketplace add TheJokersThief/coding-agent-primitives
   claude plugin install perch@coding-agent-primitives
   ```

4. For Codex (not tested), add the marketplace:

   ```sh
   codex plugin marketplace add TheJokersThief/coding-agent-primitives
   ```

   Then start `codex`, enter `/plugins`, select `perch` and install it. To update, run `codex plugin marketplace upgrade` and install `perch` again.

5. For Antigravity (not tested), clone this repository and install the plugin:

   ```sh
   git clone https://github.com/TheJokersThief/coding-agent-primitives
   agy plugin install ./coding-agent-primitives/plugin
   ```

   To update, run `git pull` in the clone and install the plugin again.

`perch update` updates the plugin for Claude Code only. To update, run `perch update`. For automatic updates, set `PERCH_AUTO_UPDATE=1`. See [usage](docs/usage.md#updates).

### Use

| Command | Result |
| --- | --- |
| `perch pr watch <pr>` | A line for each change, until the CI checks are complete. |
| `perch pr watch <pr> --until review` | The same, until a person reviews. |
| `perch pr watch <pr> --until merged` | The same, until the merge. |
| `perch pr watch <pr> --stack` | The same, for the pull requests below and above too. |
| `perch pr status <pr>` | The state now. |
| `perch pr show <item> --pr <n>` | The text of a review or comment. |
| `perch pr reset <pr>` | Forgets what the watch reported. |

`<pr>` is a URL, a number or a branch. Run `perch help` for all flags.

In Claude Code, run `perch pr watch` with the Monitor tool and `timeout_ms` 1800000. In an agent without a Monitor tool, run it as a background task.

Only the owner, members, collaborators, reviewers with push access and bots wake a watch. Text from other people appears only when you run `perch pr show`, between markers that say it is untrusted.

### The plugin hook

Only the Claude Code plugin has the hook. The hook denies a foreground `perch pr watch`, loops and `sleep` calls that read a pull request, `gh pr checks --watch` and `gh event listen`. To run such a command on purpose, add the comment `# perch:allow` to it.
