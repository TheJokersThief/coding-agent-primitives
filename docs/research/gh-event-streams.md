# GitHub Event Streams and `gh event listen`: limits and behaviour

Date of research: 2026-12-18. Version of `gh`: 2.108.0.

GitHub Event Streams is in public preview. GitHub can change the API, the event types and the limits with short notice [D].

## How to read the sources

| Mark | Meaning |
| --- | --- |
| [D] | [GitHub Docs: Using GitHub Event Streams][D] |
| [H] | `gh event listen --help`, version 2.108.0 |
| [S] | [`cli/cli` source, tag `v2.108.0`][S] |
| [R] | [`cli/cli` release notes for v2.108.0][R] |
| [G] | [GitHub Community feedback discussion][G]. Each claim says if GitHub staff or a user wrote it. |
| [T] | Test that we made on 2026-12-18 with a user token |
| **Unverified** | No primary source or test confirms the claim |

## Summary

- One subscription covers one pull request. It stops after 24 hours. An account can have 100 active subscriptions [D].
- There is no replay. A client must read the pull request after it attaches and after each event [D][H].
- Events are small. They say that something changed and give an `api_url`. Only the check suite event also gives a result [D].
- `gh event listen` reconnects by itself. With `--resource`, it also makes a new subscription when the old one expires [S].
- There is no "all checks completed" event. Commit statuses cause no event [D].

## Access and authentication

- Access is by waitlist. An account without access gets HTTP 403 [D].
- Only `github.com` is supported. GitHub Enterprise Server and GHE.com are not [D][S].
- Use a user token or a GitHub App installation token. An App that authenticates as itself is not supported. Read access to the pull request is necessary [D].
- Installation tokens have a preview limit: the API rejects the check suite event type with HTTP 422. A user reported this and GitHub staff confirmed it [G]. The docs do not mention it.
- The `GITHUB_TOKEN` of GitHub Actions is an installation token [D].

## Event types

All types start with `com.github.pull_request.` and end with `.v1`.

| Type | Sent when | `data.api_url` points to |
| --- | --- | --- |
| `review.submitted` | A review is submitted. Each single review comment and each reply also counts as a review [D]. | The review |
| `comment.created` | A conversation comment is posted [H][R]. See the note below. | The comment |
| `state.changed` | Merged, closed, reopened, ready for review, or changed to draft [D][H] | The pull request |
| `head.changed` | The head commit changes [D] | The pull request |
| `merge_conflict` | GitHub finds a merge conflict [D] | The pull request |
| `check_suite.status.changed` | A check suite on the head commit completes, with any result [D] | The check suite |

Notes:

- **Conversation comments.** The docs and the discussion post say that these comments cause no event yet [D][G]. `gh` 2.108.0 adds the `comment.created` type and says that GitHub now sends it [R][H]. The API accepted a subscription with this type [T]. **Unverified:** we did not see one of these events, because no comment was posted during the test.
- **Merge conflicts.** GitHub looks for a conflict only after someone views or requests the pull request. Thus this event can be late [D].
- **Check suites.** A pull request usually has one suite for each app. One push can cause many events. A new run causes a new event [D].
- **Not available:** "all checks completed", commit statuses, queued or in-progress states, resolved review threads, base branch changes, and workflow runs after a merge [D][G].
- An unknown type gives HTTP 422 with the name of the type [T].
- GitHub staff wrote that they plan replay "over the next few months". They also wrote that they explore an "all checks finished" event, with no commitment [G].

## Payload

Each event is one [CloudEvent](https://cloudevents.io/) JSON object on one line [H][D]. This is a real event [T]:

```json
{
  "specversion": "1.0",
  "id": "e99b1fc8-5d40-5c51-ac5b-67a1b6c37890",
  "source": "https://api.github.com/repositories/75821432",
  "type": "com.github.pull_request.check_suite.status.changed.v1",
  "subject": "pulls/254327",
  "datacontenttype": "application/json",
  "dataschema": "https://api.github.com/schemas/events/pull-request-check-suite-status-changed/1.0.0/schema.json",
  "time": "2026-12-18T22:07:36.273900032Z",
  "data": {
    "api_url": "https://api.github.com/repositories/75821432/check-suites/136202169009",
    "conclusion": "success"
  }
}
```

- The repository is identified by its numeric ID, not by owner and name. This applies to `source` and `api_url` [T].
- `subject` gives the pull request number [T].
- The event has no actor, review state, head SHA, app name or comment text [D][T]. Fetch `api_url` to get them.
- `data.conclusion` is one of `success`, `failure`, `neutral`, `cancelled`, `timed_out`, `action_required`, `stale`, `skipped`, `startup_failure` or `unknown` [D]. In a small sample, 6 of 14 events were `skipped` [T].

## Delivery guarantees

- The stream is live only. These events are lost [D][S]:
  - events before the stream opens
  - events in a short period immediately after the subscription is made (the length is **unverified**; the docs do not give it)
  - events while the client is disconnected
- An event can arrive more than once, and events can arrive out of order [D]. Use `api_url` to find repeats of review and check suite events [D]. A repeated event counts towards `--count` [S].
- Two listeners on one subscription each got all the events: 14 of 14 were the same [T].

## Limits

| Limit | Value | Source |
| --- | --- | --- |
| Pull requests for each subscription | 1 | [D] |
| Life of a subscription | 24 hours from creation. No renewal. | [D] |
| Active subscriptions for each user, app or installation token | 100. More gives HTTP 422 "Subscription limit exceeded". | [D] |
| Open streams at the same time | No documented limit. **Unverified.** | |
| REST rate limit | Subscription requests use the `core` rate limit (seen on the list request) [T]. The cost of an open stream is **unverified**. | [T] |

## Lifecycle of `gh event listen`

### Subscriptions

- `--resource` with `--event` makes a subscription. If one is active with the same pull request and the same set of types, the API gives that one back [D][S][T]. The web URL and the REST URL give the same subscription [T].
- Thus two processes can share a subscription. If one deletes it, the other stops.
- A subscription that is used again keeps its old expiry time [T].
- `gh event listen` does not delete the subscription when it exits [D].
- `--subscription <id>` attaches to an existing subscription. You cannot use it with `--event` [S].
- GitHub staff wrote that a subscription made with an installation token belongs to the installation, so a new token can attach to it [G].

### Output

- Events go to stdout. Status messages go to stderr [H][S].
- When the stream opens, stderr shows these two lines [T][S]:

  ```text
  Listening for events.
  Changes made before this point are not reported; read the current state now.
  ```

- Without `--count` or `--follow`, the command exits after the first event [H].
- `--jq` and `--template` cannot be used together. A bad `--jq` expression fails before the subscription is made [S][T].

### Exit status

| Status | Cause | Source |
| --- | --- | --- |
| 0 | The command got the number of events that you asked for | [S] |
| 8 | `--timeout` ended. Events that arrived before it are already on stdout. | [H][S][T] |
| 1 | All other failures: bad URL or type, pull request not found, no preview access, limit reached, subscription deleted or not found, access revoked | [S][T] |
| 4 | Authentication is necessary. This is the general `gh` rule. **Unverified** for this command. | `gh help exit-codes` |
| 143 | Stopped by `SIGTERM` (the shell reports the signal) | [T] |

The status does not tell one failure from another. Only the text on stderr does.

### Reconnection

The server ends a stream with a `github.stream.end` frame that has an `outcome` [D]. `gh` does this [S]:

| Condition | With `--resource` | With `--subscription` |
| --- | --- | --- |
| `outcome: reconnect`, a closed connection, or a read error | Reconnects | Reconnects |
| No data for 45 seconds | Reconnects | Reconnects |
| Subscription expired | Makes a new one and prints `Listening for events on a new subscription.` | Exits 1 |
| Subscription deleted | Exits 1 | Exits 1 |
| Access revoked | Exits 1 | Exits 1 |
| HTTP 5xx or network error | Retries | Retries |

- The delay starts at 1 second and doubles to 30 seconds, with random jitter. `gh` obeys `Retry-After` [S].
- There is no limit on the number of retries. Without `--timeout`, the command can retry with no end [S].
- After a reconnection, `gh` prints the "Listening for events" lines again. The client must read the pull request again [S].
- The server sends heartbeats while the stream is idle. The docs say within 15 seconds [D]. A source comment says each 9 seconds [S].
- A closed or merged pull request does not stop the listener. A subscription to a merged pull request is accepted and waits until the timeout [T]. The client must read the state and stop.
- The docs say that deleting a subscription does not close its open streams [D]. In our test, the open listener exited 1 with "was deleted" [T]. Do not depend on either behaviour.

## Other facts that affect a wrapper

- Since 2.105.0, `gh` prints a hint on stderr that tells agents to use `gh event listen`. It does this on some `gh pr` and `gh api` commands [S][D]. There is [an open request for a way to turn it off](https://github.com/cli/cli/issues/15113). A wrapper that calls `gh` must keep stderr apart from data.
- The API has five routes: create, list, get, delete and stream [D]. A client can call them without `gh event`.
- One user measured 5 pull requests until merge: 65 events, merge events 2 to 3 seconds after the merge, and two 45-second disconnects that `gh` recovered from [G]. **Unverified** by us.

[D]: https://docs.github.com/en/integrations/how-tos/using-github-event-streams
[S]: https://github.com/cli/cli/tree/v2.108.0/pkg/cmd/event
[R]: https://github.com/cli/cli/releases/tag/v2.108.0
[G]: https://github.com/orgs/community/discussions/211595
