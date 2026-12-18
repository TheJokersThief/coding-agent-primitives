// Package hook is the PreToolUse hook of the perch plugin. It stops an agent
// that waits on a pull request in a way that blocks the session or polls.
package hook

import (
	"encoding/json"
	"io"
	"path"
	"regexp"
	"slices"
	"strings"
)

// allow is the comment that lets a command pass. The reasons do not name it, so
// that an agent does not add it to get a loop through.
const allow = "# perch:allow"

const (
	reasonForeground = "perch pr watch blocks the session in a Bash call. Run the same command with the Monitor tool, timeout_ms 1800000."
	reasonPolling    = "Do not poll a pull request. Run this with the Monitor tool, timeout_ms 1800000: perch pr watch <pr>. " +
		"It prints a line for each change. For one read, run: perch pr status <pr>."
)

// PreToolUse reads the hook input and writes a denial, or nothing to permit.
// Input that it cannot read is permitted, so that a fault blocks no command.
func PreToolUse(in io.Reader, out io.Writer) {
	var call struct {
		ToolName  string `json:"tool_name"`
		ToolInput struct {
			Command         string `json:"command"`
			RunInBackground bool   `json:"run_in_background"`
		} `json:"tool_input"`
	}
	if json.NewDecoder(in).Decode(&call) != nil || call.ToolName != "Bash" && call.ToolName != "Monitor" {
		return
	}
	foreground := call.ToolName == "Bash" && !call.ToolInput.RunInBackground
	reason := judge(call.ToolInput.Command, foreground)
	if reason == "" {
		return
	}
	_ = json.NewEncoder(out).Encode(map[string]any{"hookSpecificOutput": map[string]string{
		"hookEventName":            "PreToolUse",
		"permissionDecision":       "deny",
		"permissionDecisionReason": reason,
	}})
}

var (
	assignment = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*=`)
	prPath     = regexp.MustCompile(`pulls|check-runs|check-suites|/status(es)?\b|pullRequest`)
	// keywords can come before the name of a command.
	keywords = []string{"do", "then", "else", "if", "elif", "!", "{", "time", "nohup", "env", "command", "exec", "rtk", "proxy"}
)

func judge(script string, foreground bool) string {
	if strings.Contains(script, allow) {
		return ""
	}
	loop, slept, pollAfterSleep, read := false, false, false, false
	for _, words := range commands(script) {
		words, inLoop := strip(words)
		loop = loop || inLoop
		if len(words) == 0 {
			continue
		}
		switch name, args := path.Base(words[0]), words[1:]; {
		case name == "perch" && starts(args, "pr", "watch") && foreground:
			return reasonForeground
		case name == "gh" && starts(args, "event", "listen"):
			return reasonPolling
		case name == "gh" && starts(args, "pr", "checks") && slices.Contains(args, "--watch"):
			return reasonPolling
		case name == "watch" && strings.Contains(strings.Join(args, " "), "gh pr"):
			return reasonPolling
		case name == "sleep":
			slept = true
		case name == "gh" && readsPullRequest(args):
			read = true
			pollAfterSleep = pollAfterSleep || slept
		}
	}
	if pollAfterSleep || loop && slept && read {
		return reasonPolling
	}
	return ""
}

// strip removes the words before the name of a command, and reports a loop.
func strip(words []string) (rest []string, loop bool) {
	for len(words) > 0 {
		switch w := words[0]; {
		case w == "while" || w == "until":
			loop = true
		case w == "for":
			// The rest of this command is the variable and its values.
			return nil, true
		case w == "timeout" && len(words) > 1:
			words = words[1:]
		case slices.Contains(keywords, w), assignment.MatchString(w):
		default:
			return words, loop
		}
		words = words[1:]
	}
	return words, loop
}

func starts(args []string, first ...string) bool {
	return len(args) >= len(first) && slices.Equal(args[:len(first)], first)
}

func readsPullRequest(args []string) bool {
	if len(args) < 2 {
		return false
	}
	switch args[0] {
	case "pr":
		return slices.Contains([]string{"view", "checks", "status", "list"}, args[1])
	case "api":
		return prPath.MatchString(strings.Join(args[1:], " "))
	}
	return false
}
