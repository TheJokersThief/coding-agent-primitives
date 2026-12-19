#!/usr/bin/env python3
"""Check perch against real GitHub before a release.

It opens a temporary pull request, then watches it two times: with event streams
and with polling. In each watch it pushes a commit, waits for the checks and
closes the pull request. At the end it deletes the temporary branch.

It needs gh, logged in with push access, and a perch binary.
"""

import argparse
import os
import pathlib
import queue
import subprocess
import sys
import tempfile
import threading

BRANCH = "perch-smoke-temporary"
ROOT = pathlib.Path(__file__).resolve().parent.parent


def sh(*args):
    return subprocess.run(args, check=True, capture_output=True, text=True, cwd=ROOT).stdout.strip()


def push_commit():
    """Start new checks. The commit changes no file and touches no checkout."""
    tip = sh("git", "ls-remote", "origin", "refs/heads/" + BRANCH).split()
    if tip:
        sh("git", "fetch", "-q", "origin", BRANCH)
    parent = tip[0] if tip else sh("git", "rev-parse", "HEAD")
    commit = sh("git", "commit-tree", parent + "^{tree}", "-p", parent, "-m", "test: smoke commit")
    sh("git", "push", "-q", "origin", f"{commit}:refs/heads/{BRANCH}")


def open_pull_request(base):
    push_commit()
    url = sh("gh", "pr", "list", "--head", BRANCH, "--state", "open", "--json", "url", "--jq", ".[0].url // \"\"")
    return url or sh("gh", "pr", "create", "--draft", "--base", base, "--head", BRANCH,
                     "--title", "test: temporary pull request for the smoke check",
                     "--body", "Temporary. The smoke script closes it. Do not merge.")


class Watch:
    def __init__(self, perch, url, path, state_dir):
        env = dict(os.environ, PATH=path, PERCH_STATE_DIR=state_dir)
        self.process = subprocess.Popen([perch, "pr", "watch", url, "--until", "merged", "--deadline", "8m"],
                                        stdout=subprocess.PIPE, text=True, env=env)
        self.lines = []
        self.queue = queue.Queue()
        threading.Thread(target=self._read, daemon=True).start()

    def _read(self):
        assert self.process.stdout is not None
        for line in self.process.stdout:
            self.queue.put(line.rstrip("\n"))
        self.queue.put(None)

    def expect(self, tag):
        """Wait for a line that starts with tag."""
        while True:
            try:
                line = self.queue.get(timeout=300)
            except queue.Empty:
                raise SystemExit(f"FAIL: no {tag} line in 5 minutes")
            if line is None:
                raise SystemExit(f"FAIL: perch ended before a {tag} line")
            print("    " + line, flush=True)
            self.lines.append(line)
            if line.startswith(tag):
                return


def check(mode, perch, url, path):
    print(f"{mode}:", flush=True)
    with tempfile.TemporaryDirectory() as state_dir:
        watch = Watch(perch, url, path, state_dir)
        try:
            watch.expect("[snapshot]")
            push_commit()
            watch.expect("[push]")
            watch.expect("[ci_complete]")
            sh("gh", "pr", "close", url)
            watch.expect("[closed]")
            watch.expect("[end]")
            if watch.process.wait(timeout=60) != 0:
                raise SystemExit("FAIL: perch did not exit with status 0")
        finally:
            watch.process.kill()
    polled = any(line.startswith("[polling]") for line in watch.lines)
    if polled != (mode == "polling"):
        raise SystemExit(f"FAIL: the {mode} watch {'polled' if polled else 'did not poll'}")
    print(f"PASS: {mode}")


def without_events(directory):
    """Put a gh in front of the real one that refuses to listen for events."""
    real = sh("which", "gh")
    fake = pathlib.Path(directory) / "gh"
    fake.write_text(f'#!/bin/sh\n[ "$1" = event ] && exit 1\nexec "{real}" "$@"\n')
    fake.chmod(0o755)
    return directory + os.pathsep + os.environ["PATH"]


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--perch", required=True, help="path of the perch binary to check")
    parser.add_argument("--base", default="main", help="base branch of the temporary pull request")
    args = parser.parse_args()
    perch = str(pathlib.Path(args.perch).resolve())

    url = open_pull_request(args.base)
    print(url)
    try:
        check("events", perch, url, os.environ["PATH"])
        sh("gh", "pr", "reopen", url)
        with tempfile.TemporaryDirectory() as directory:
            check("polling", perch, url, without_events(directory))
    finally:
        if sh("gh", "pr", "view", url, "--json", "state", "--jq", ".state") == "OPEN":
            sh("gh", "pr", "close", url)
        sh("git", "push", "-q", "origin", "--delete", BRANCH)


if __name__ == "__main__":
    sys.exit(main())
