package github

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeGH puts a gh script on PATH.
func fakeGH(t *testing.T, script string) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte("#!/bin/sh\n"+script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func signals(t *testing.T, pr PR) []Signal {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var got []Signal
	for s := range (&GH{RetryDelay: time.Millisecond}).Listen(ctx, pr, time.Hour) {
		got = append(got, s)
	}
	return got
}

func TestAttachAndEventsWake(t *testing.T) {
	args := filepath.Join(t.TempDir(), "args")
	fakeGH(t, `echo "$@" > `+args+`
echo "Listening for events." >&2
echo "Changes made before this point are not reported; read the current state now." >&2
echo '{"type":"com.github.pull_request.head.changed.v1"}'
exit 8`)
	got := signals(t, pull)
	// The two streams of the process have no order between them.
	if len(got) != 2 || got[0].Fallback+got[1].Fallback != "" || got[0].Attached == got[1].Attached {
		t.Errorf("got %+v", got)
	}
	recorded, _ := os.ReadFile(args)
	for _, want := range []string{"event listen", "--resource " + pull.URL, "--follow", "--timeout 3600s", "comment.created.v1", "check_suite.status.changed.v1"} {
		if !strings.Contains(string(recorded), want) {
			t.Errorf("no %q in %s", want, recorded)
		}
	}
}

func TestEachCauseThatStopsEventsHasAReason(t *testing.T) {
	cases := map[string]string{
		`unknown command "event" for "gh"`:                  "old_gh",
		"HTTP 403: you do not have access to Event Streams": "no_access",
		"HTTP 422: Subscription limit exceeded":             "subscription_limit",
		"HTTP 422: unsupported event type":                  "events_rejected",
		"something else":                                    "events_failed",
	}
	for stderr, want := range cases {
		fakeGH(t, "echo '"+strings.ReplaceAll(stderr, "'", "")+"' >&2; exit 1")
		if got := signals(t, pull); len(got) != 1 || got[0].Fallback != want {
			t.Errorf("%s: got %+v, want %s", stderr, got, want)
		}
	}
}

func TestOnlyGitHubDotComHasEvents(t *testing.T) {
	fakeGH(t, "exit 99")
	pr := pull
	pr.Host = "ghe.example.com"
	if got := signals(t, pr); len(got) != 1 || got[0].Fallback != "ghes" {
		t.Errorf("got %+v", got)
	}
}

func TestALostStreamRestartsWithNoNewsThenGivesUp(t *testing.T) {
	fakeGH(t, `echo "Listening for events." >&2; echo "stream lost" >&2; exit 1`)
	got := signals(t, pull)
	if len(got) != 4 || !got[0].Attached || got[3].Fallback != "events_failed" {
		t.Errorf("got %+v", got)
	}
}
