# Glossary

**Watch**: The full wait on one pull request, from the first start until it ends. A watch can contain more than one run.
_Avoid_: monitor (the Claude Code tool), subscription.

**Run**: One process of the watch command. A run holds one watch for each pull request that it covers. A run that ends at its deadline does not end the watch.
_Avoid_: session (a session of the coding agent).

**Snapshot**: The summary of the current state of a pull request that each run reports first.

**Re-arm**: To start a new run for a watch that did not end.

**Quiet run**: A run that ends at its deadline and reported no change.

**Change**: One difference in the state of a pull request that a run reports on one line.
_Avoid_: event (the message from GitHub Event Streams, which only says that something changed).

**Trusted author**: A repository owner, organization member, collaborator, bot, or a reviewer with push access. Only the activity of a trusted author wakes the agent by default.

**Stack**: Open pull requests in one repository that are linked because the base branch of one is the head branch of another.
