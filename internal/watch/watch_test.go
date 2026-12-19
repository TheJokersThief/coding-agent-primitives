package watch_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

const url = "https://github.com/o/r/pull/12"

var start = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

// autoClock moves to the end of each wait at once, so a run takes no time.
type autoClock struct{ now time.Time }

func (c *autoClock) Now() time.Time { return c.now }

func (c *autoClock) After(d time.Duration) <-chan time.Time {
	c.now = c.now.Add(d)
	ch := make(chan time.Time, 1)
	ch <- c.now
	return ch
}

// world is what GitHub reports after a given time.
type world struct {
	clock *autoClock
	at    func(elapsed time.Duration) (github.State, error)
}

func (w world) Resolve(context.Context, string, string) (github.PR, error) {
	return pull, nil
}

func (w world) Stack(_ context.Context, pr github.PR) ([]github.PR, error) {
	return []github.PR{pr}, nil
}

func (w world) Item(context.Context, github.PR, string, string) (github.Item, error) {
	return github.Item{}, nil
}

func (w world) State(context.Context, github.PR) (github.State, error) {
	return w.at(w.clock.now.Sub(start))
}

func open(checks ...github.Check) github.State {
	return github.State{State: "OPEN", Mergeable: "MERGEABLE", Head: "aaaaaaaaaa", PRAuthor: "ada", Viewer: "ada", Checks: checks}
}

func check(name, result string) github.Check {
	return github.Check{ID: name, Name: name, Done: result != "", Failed: result == "fail", Skipped: result == "skip"}
}

// harness runs watches that share saved state and a clock.
type harness struct {
	t     *testing.T
	clock *autoClock
	store watch.Store
}

func newHarness(t *testing.T) *harness {
	return &harness{t: t, clock: &autoClock{now: start}, store: watch.Store{Dir: t.TempDir(), Session: "s1"}}
}

func (h *harness) run(until string, at func(time.Duration) (github.State, error)) (int, []string) {
	h.t.Helper()
	var out strings.Builder
	began := h.clock.now
	code := watch.Run(context.Background(), watch.Config{
		Client: world{h.clock, func(e time.Duration) (github.State, error) { return at(e - began.Sub(start)) }},
		Clock:  h.clock, Store: h.store, Out: &out, Until: until, Deadline: 29 * time.Minute,
	}, pull)
	return code, strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n")
}

func steady(s github.State) func(time.Duration) (github.State, error) {
	return func(time.Duration) (github.State, error) { return s, nil }
}

// steps gives the state of the last step that is due.
func steps(minute map[int]github.State) func(time.Duration) (github.State, error) {
	return func(e time.Duration) (github.State, error) {
		best := 0
		for m := range minute {
			if time.Duration(m)*time.Minute <= e && m > best {
				best = m
			}
		}
		return minute[best], nil
	}
}

func expect(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const rearm = "run with Monitor (timeout_ms 1800000), or, only without a Monitor tool, as a background task: perch pr watch " + url

func TestChecksReportFailuresAtOnceAndEndWhenAllComplete(t *testing.T) {
	lint := check("lint", "fail")
	lint.URL = "https://github.com/o/r/actions/runs/9"
	code, out := newHarness(t).run("checks", steps(map[int]github.State{
		0: open(check("lint", ""), check("test", ""), check("docs", "")),
		2: open(lint, check("test", ""), check("docs", "skip")),
		4: open(lint, check("test", "pass"), check("docs", "skip")),
	}))
	if code != 0 {
		t.Errorf("code %d", code)
	}
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=0/3 failed=0 review=none merge=clean others=0",
		`[ci_failed] pr=12 check="lint" sha=aaaaaaa url=https://github.com/o/r/actions/runs/9`,
		"[ci_complete] pr=12 passed=1 failed=1 skipped=1",
		"[end] pr=12 reason=checks_complete",
		"NEXT: fix the failed checks, push, then "+rearm)
}

func TestPassingChecksWaitForTheSettleTime(t *testing.T) {
	h := newHarness(t)
	_, out := h.run("checks", steady(open(check("test", "pass"))))
	if got := h.clock.now.Sub(start); got != time.Minute {
		t.Errorf("ended after %v", got)
	}
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=1/1 failed=0 review=none merge=clean others=0",
		"[ci_complete] pr=12 passed=1 failed=0 skipped=0",
		"[end] pr=12 reason=checks_complete")
}

func TestARerunOfTheCommandShowsOnlyNewChanges(t *testing.T) {
	h := newHarness(t)
	h.run("checks", steady(open(check("lint", "fail"))))

	fixed := open(check("lint", "pass"))
	fixed.Head = "bbbbbbbbbb"
	_, out := h.run("checks", steady(fixed))
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=1/1 failed=0 review=none merge=clean others=0",
		"[push] pr=12 sha=bbbbbbb",
		"[ci_complete] pr=12 passed=1 failed=0 skipped=0",
		"[end] pr=12 reason=checks_complete")

	_, out = h.run("checks", steady(fixed))
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=1/1 failed=0 review=none merge=clean others=0",
		"[end] pr=12 reason=checks_complete")
}

func TestStateChangesAndConflictEndTheWatch(t *testing.T) {
	draft := open(check("test", ""))
	draft.Draft = true
	conflict := open(check("test", ""))
	conflict.Mergeable = "CONFLICTING"
	_, out := newHarness(t).run("merged", steps(map[int]github.State{0: open(check("test", "")), 1: draft, 2: open(check("test", "")), 3: conflict}))
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=0/1 failed=0 review=none merge=clean others=0",
		"[state] pr=12 value=draft",
		"[state] pr=12 value=ready",
		"[conflict] pr=12",
		"[end] pr=12 reason=conflict",
		"NEXT: resolve the merge conflict, push, then "+rearm+" --until merged")
}

func TestMergeEndsTheWatch(t *testing.T) {
	merged := open()
	merged.State, merged.Mergeable = "MERGED", "UNKNOWN"
	_, out := newHarness(t).run("merged", steps(map[int]github.State{0: open(check("test", "pass")), 7: merged}))
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=1/1 failed=0 review=none merge=clean others=0",
		"[ci_complete] pr=12 passed=1 failed=0 skipped=0",
		"[merged] pr=12",
		"[end] pr=12 reason=merged")
}

func TestNoChecksEndsAfterFiveMinutes(t *testing.T) {
	h := newHarness(t)
	_, out := h.run("checks", steady(open()))
	if got := h.clock.now.Sub(start); got != 5*time.Minute {
		t.Errorf("ended after %v", got)
	}
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=none failed=0 review=none merge=clean others=0",
		"[no_checks] pr=12",
		"[end] pr=12 reason=no_checks")
}

func TestQuietRunsStopAfterTwo(t *testing.T) {
	h := newHarness(t)
	pending := steady(open(check("test", "")))
	snap := "[snapshot] pr=" + url + " state=open ci=0/1 failed=0 review=none merge=clean others=0"

	code, out := h.run("checks", pending)
	if code != 0 || h.clock.now.Sub(start) != 29*time.Minute {
		t.Errorf("code %d after %v", code, h.clock.now.Sub(start))
	}
	expect(t, out, snap, "NEXT: the deadline passed; "+rearm)

	_, out = h.run("checks", pending)
	expect(t, out, snap, "NEXT: stop: 2 runs had no change. Do not run perch again. Tell the user that pull request 12 still waits for: checks")
}

func TestOnlyANewReviewByATrustedPersonEndsAReviewWait(t *testing.T) {
	review := func(id, login string, bot bool) github.Review {
		return github.Review{ID: id, Verdict: "COMMENTED", Author: github.Author{Login: login, Association: "MEMBER", Bot: bot}}
	}
	old := open()
	old.Reviews = []github.Review{review("1", "sam", false)}
	mine, bot, theirs := old, old, old
	mine.Reviews = append([]github.Review{}, review("1", "sam", false), review("2", "ada", false))
	bot.Reviews = append([]github.Review{}, review("1", "sam", false), review("2", "ada", false), review("3", "robot", true))
	theirs.Reviews = append([]github.Review{}, review("1", "sam", false), review("4", "kit", false))
	h := newHarness(t)
	_, out := h.run("review", steps(map[int]github.State{0: old, 1: mine, 2: bot, 3: theirs}))
	if got := h.clock.now.Sub(start); got != 3*time.Minute {
		t.Errorf("ended after %v: %v", got, out)
	}
	if out[len(out)-2] != "[end] pr=12 reason=reviewed" {
		t.Errorf("got %v", out)
	}
}

func TestTemporaryErrorsRetryAndWarnOneTime(t *testing.T) {
	broken := &github.Error{Code: github.CodeGHFailed, Message: "HTTP 502\nbad"}
	merged := open()
	merged.State = "MERGED"
	_, out := newHarness(t).run("merged", func(e time.Duration) (github.State, error) {
		switch {
		case e == 0:
			return open(), nil
		case e < 6*time.Minute:
			return github.State{}, broken
		}
		return merged, nil
	})
	expect(t, out,
		"[snapshot] pr="+url+" state=open ci=none failed=0 review=none merge=clean others=0",
		`[warn] pr=12 code=disconnected msg="HTTP 502 bad"`,
		"[merged] pr=12",
		"[end] pr=12 reason=merged")
}

func TestPermanentErrorEndsTheRun(t *testing.T) {
	code, out := newHarness(t).run("checks", func(e time.Duration) (github.State, error) {
		if e == 0 {
			return open(check("test", "")), nil
		}
		return github.State{}, &github.Error{Code: github.CodeAuth, Message: "HTTP 401"}
	})
	if code != 1 || len(out) != 3 || out[1] != `[error] pr=12 code=auth msg="HTTP 401"` || out[2] != "NEXT: run: gh auth login" {
		t.Errorf("got %d %v", code, out)
	}
}

func TestResetForgetsWhatWasReported(t *testing.T) {
	h := newHarness(t)
	h.run("checks", steady(open(check("lint", "fail"))))
	if err := h.store.Delete(url); err != nil {
		t.Fatal(err)
	}
	_, out := h.run("checks", steady(open(check("lint", "fail"))))
	if !strings.Contains(strings.Join(out, "\n"), "[ci_failed] pr=12") {
		t.Errorf("got %v", out)
	}
}
