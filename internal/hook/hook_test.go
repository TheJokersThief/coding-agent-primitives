package hook_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/TheJokersThief/coding-agent-primitives/internal/hook"
)

func input(tool, command string, background bool) string {
	data, _ := json.Marshal(map[string]any{
		"tool_name":  tool,
		"tool_input": map[string]any{"command": command, "run_in_background": background},
	})
	return string(data)
}

func answer(t *testing.T, in string) string {
	t.Helper()
	var out strings.Builder
	hook.PreToolUse(strings.NewReader(in), &out)
	return out.String()
}

func TestDenies(t *testing.T) {
	for _, command := range []string{
		"perch pr watch 12",
		"cd repo && /usr/local/bin/perch pr watch 12 --stack",
		"gh pr checks 12 --watch",
		"gh pr checks --watch 12 && echo done",
		"gh event listen --resource https://github.com/o/r/pull/1 --event x",
		"while true; do gh pr view 12 --json state; sleep 60; done",
		`until [ "$(gh pr view 12 --json state --jq .state)" = MERGED ]; do sleep 30; done`,
		"for i in 1 2 3; do sleep 60\n gh api repos/o/r/commits/abc/check-runs; done",
		"sleep 120 && gh pr checks 12",
		"sleep 90; gh api repos/o/r/pulls/12",
		"sleep 5 && GH_PAGER= timeout 10 gh pr view 12",
		"watch -n 30 gh pr checks 12",
		"state=`sleep 60; gh pr view 1`",
	} {
		got := answer(t, input("Bash", command, false))
		var decision struct {
			HookSpecificOutput struct {
				HookEventName, PermissionDecision, PermissionDecisionReason string
			}
		}
		if err := json.Unmarshal([]byte(got), &decision); err != nil {
			t.Errorf("%q: got %q", command, got)
			continue
		}
		d := decision.HookSpecificOutput
		if d.HookEventName != "PreToolUse" || d.PermissionDecision != "deny" || !strings.Contains(d.PermissionDecisionReason, "perch pr watch") ||
			strings.Contains(d.PermissionDecisionReason, "perch:allow") {
			t.Errorf("%q: got %+v", command, d)
		}
	}
}

func TestPermits(t *testing.T) {
	for _, in := range []string{
		input("Monitor", "perch pr watch 12", false),
		input("Bash", "perch pr watch 12", true),
		input("Bash", "perch pr status 12 && perch pr show review/1 --pr 12", false),
		input("Bash", "gh pr view 12", false),
		input("Bash", "gh pr checks 12; sleep 1", false),
		input("Bash", "for n in 1 2; do gh pr view $n; done", false),
		input("Bash", "gh run watch 99", false),
		input("Bash", "while true; do gh run view 99; sleep 30; done", false),
		input("Bash", "while ! curl -sf localhost:8080; do sleep 1; done", false),
		input("Bash", "sleep 60 && gh issue view 3", false),
		input("Bash", `git commit -m "stop using gh pr checks --watch; sleep 5 && gh pr view"`, false),
		input("Bash", "echo 'perch pr watch 12' # perch pr watch 12", false),
		input("Bash", "cat > notes <<'EOF'\nsleep 60 && gh pr view 1\nEOF", false),
		input("Bash", "gh pr checks 12 --watch # perch:allow", false),
		input("Read", "perch pr watch 12", false),
		"not JSON",
		"",
	} {
		if got := answer(t, in); got != "" {
			t.Errorf("%s: got %q", in, got)
		}
	}
}
