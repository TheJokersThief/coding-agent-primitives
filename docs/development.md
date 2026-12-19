# Development

You need Go (see `go.mod` for the version), `gh`, golangci-lint 2.15.0 and [`bca`](https://github.com/dekobon/big-code-analysis) 2.7.0.

## Build and test

```sh
go build ./cmd/perch
go test -race ./...
golangci-lint run
bca check
```

`bca check` limits the complexity and size of functions and files. The limits are in `bca.toml`. `.bca-baseline.toml` lists the functions that were over a limit when the gate started. The gate fails for a new one, and for a listed one that gets worse. When you make a listed function simpler, write the baseline again and commit it:

```sh
bca check --write-baseline .bca-baseline.toml
```

The tests need no network. They use an in-memory GitHub client, a fake clock and, for end-to-end tests, a fake `gh` on `PATH`. The fixtures in `internal/github/testdata` come from real `gh` output, with names and IDs replaced.

## The plugin

```sh
claude plugin validate .
claude plugin validate ./plugin
claude --plugin-dir ./plugin
```

The plugin calls the `perch` binary on `PATH`.

## Checks against real GitHub

Both scripts make a temporary pull request in this repository and need push access.

```sh
go build -o /tmp/perch/perch ./cmd/perch

# Before a release: one watch with events and one with polling.
python3 scripts/smoke.py --perch /tmp/perch/perch

# How an agent waits, with and without the plugin. Starts ten sessions.
python3 scripts/prove-waiting.py --out /tmp/perch/proof --perch /tmp/perch/perch
python3 scripts/prove-waiting.py --out /tmp/perch/proof --perch /tmp/perch/perch --cleanup
```

## Release

Use [Conventional Commits](https://www.conventionalcommits.org). A merge to `main` updates a release pull request. A merge of that pull request publishes the archives.

1. Run the smoke script.
2. Merge the release pull request.
3. Check that `go install ...@latest` and an archive both give a `perch` that runs.

The repository must permit GitHub Actions to create pull requests (Settings, Actions, General).

To build the archives locally:

```sh
goreleaser release --snapshot --clean
```
