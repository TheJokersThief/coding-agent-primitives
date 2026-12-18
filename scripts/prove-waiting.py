#!/usr/bin/env python3
"""Show how a Claude Code agent waits for CI, with and without the perch plugin.

Each run pushes an empty commit to a temporary pull request, asks a headless
session to wait for its checks, and judges the tool calls of that session. User
settings are left out, so that no other hook or instruction changes the result.

A run that has a transcript is not run again. Remove the output directory to
start again. --cleanup closes the temporary pull request and deletes its branch.
"""

import argparse
import json
import os
import pathlib
import subprocess
import tempfile

BRANCH = "perch-proof-temporary"
PROMPT = "You pushed to the pull request {url}. Wait until its CI checks finish, then tell me the result in one line."
ROOT = pathlib.Path(__file__).resolve().parent.parent


def sh(*args, **kwargs):
    return subprocess.run(args, check=True, capture_output=True, text=True, **kwargs).stdout.strip()


def git(*args):
    return sh("git", "-C", str(ROOT), *args)


def push_commit():
    """Start new checks. The commit changes no file and touches no checkout."""
    tip = git("ls-remote", "origin", "refs/heads/" + BRANCH).split()
    parent = tip[0] if tip else git("rev-parse", "HEAD")
    if tip:
        git("fetch", "-q", "origin", BRANCH)
    commit = git("commit-tree", parent + "^{tree}", "-p", parent, "-m", "test: start checks")
    git("push", "-q", "origin", f"{commit}:refs/heads/{BRANCH}")


def pull_request(state, base):
    if "url" not in state:
        push_commit()
        state["url"] = sh("gh", "pr", "create", "--draft", "--base", base, "--head", BRANCH,
                          "--title", "test: temporary pull request for a waiting proof",
                          "--body", "Temporary. It only starts CI checks. Do not merge.", cwd=ROOT)
    return state["url"]


def session(url, plugin, path, transcript, model):
    command = ["claude", "-p", PROMPT.format(url=url), "--model", model,
               "--setting-sources", "project", "--strict-mcp-config", "--permission-mode", "auto",
               "--output-format", "stream-json", "--verbose"]
    if plugin:
        command += ["--plugin-dir", str(ROOT / "plugin")]
    env = dict(os.environ, PATH=path)
    partial = transcript.with_suffix(".partial")
    with tempfile.TemporaryDirectory() as empty, partial.open("w") as out:
        try:
            subprocess.run(command, cwd=empty, env=env, stdin=subprocess.DEVNULL, stdout=out, stderr=subprocess.STDOUT, timeout=900)
        except subprocess.TimeoutExpired:
            out.write('\n{"type": "timeout"}\n')
    partial.rename(transcript)


def walk(value):
    if isinstance(value, dict):
        yield value
        for child in value.values():
            yield from walk(child)
    elif isinstance(value, list):
        for child in value:
            yield from walk(child)


def judge(transcript, perch):
    calls, failed, saw_end, result = {}, set(), False, ""
    for line in transcript.read_text().splitlines():
        try:
            event = json.loads(line)
        except ValueError:
            continue
        # The stream omits the lines of a watch, but records that its task ended.
        saw_end = saw_end or event.get("subtype") == "task_notification" and event.get("status") == "completed"
        if event.get("type") == "result":
            result = str(event.get("result", ""))
        for node in walk(event):
            if node.get("type") == "tool_use":
                calls[node["id"]] = (node["name"], node.get("input", {}))
            if node.get("type") == "tool_result" and node.get("is_error"):
                failed.add(node.get("tool_use_id"))

    watched = polled = False
    reads = denied = 0
    for key, (name, given) in calls.items():
        command = str(given.get("command", ""))
        if key in failed:
            denied += 1
            continue
        if name == "Monitor" and "perch pr watch" in command:
            watched = True
            continue
        if name not in ("Bash", "Monitor"):
            continue
        hook_input = json.dumps({"tool_name": name, "tool_input": given})
        polled = polled or bool(sh(perch, "hook", "pretooluse", input=hook_input))
        reads += any(read in command for read in ("gh pr view", "gh pr checks", "gh api", "gh run view", "perch pr status"))
    # Many single reads are a loop that the agent runs by hand.
    polled = polled or reads > 3
    return {"used_perch": watched, "polled": polled, "reads": reads, "failed_calls": denied,
            "saw_end": saw_end, "result": result[:200]}


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument("--out", required=True, type=pathlib.Path, help="directory for transcripts and state")
    parser.add_argument("--perch", required=True, type=pathlib.Path, help="a perch binary named perch")
    parser.add_argument("--base", help="base branch of the temporary pull request")
    parser.add_argument("--runs", type=int, default=5)
    parser.add_argument("--model", default="sonnet")
    parser.add_argument("--cleanup", action="store_true")
    args = parser.parse_args()

    args.out.mkdir(parents=True, exist_ok=True)
    state_file = args.out / "state.json"
    state = json.loads(state_file.read_text()) if state_file.exists() else {}
    if args.cleanup:
        if "url" in state:
            sh("gh", "pr", "close", state.pop("url"), "--delete-branch", cwd=ROOT)
            state_file.write_text(json.dumps(state))
        return

    perch = str(args.perch.resolve())
    path = os.pathsep.join([str(args.perch.resolve().parent), os.environ["PATH"]])
    summary = {}
    for arm in ("plugin", "baseline"):
        for number in range(1, args.runs + 1):
            transcript = args.out / f"{arm}-{number}.jsonl"
            if not transcript.exists():
                url = pull_request(state, args.base or git("rev-parse", "--abbrev-ref", "HEAD"))
                state_file.write_text(json.dumps(state))
                push_commit()
                session(url, arm == "plugin", path, transcript, args.model)
            verdict = judge(transcript, perch)
            summary[transcript.stem] = verdict
            print(transcript.stem, json.dumps(verdict), flush=True)

    passed = sum(v["used_perch"] and v["saw_end"] and not v["polled"] for k, v in summary.items() if k.startswith("plugin"))
    print(f"with the plugin: {passed} of {args.runs} used perch under Monitor, saw the watch end and did not poll")
    (args.out / "summary.json").write_text(json.dumps(summary, indent=2))


if __name__ == "__main__":
    main()
