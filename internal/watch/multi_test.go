package watch_test

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

func numbered(n int) github.PR {
	return github.PR{URL: fmt.Sprintf("https://github.com/o/r/pull/%d", n), Host: "github.com", Owner: "o", Repo: "r", Number: n}
}

// many gives each pull request its own states over time.
type many struct {
	world
	states map[int]func(time.Duration) (github.State, error)
}

func (m many) State(_ context.Context, pr github.PR) (github.State, error) {
	return m.states[pr.Number](m.clock.now.Sub(start))
}

func TestEachPullRequestEndsOnItsOwn(t *testing.T) {
	merged := open()
	merged.State = "MERGED"
	clock := &autoClock{now: start}
	var out strings.Builder
	code := watch.Run(context.Background(), watch.Config{
		Client: many{world{clock: clock}, map[int]func(time.Duration) (github.State, error){
			12: steps(map[int]github.State{0: open(check("test", "")), 2: merged}),
			13: steady(open(check("test", ""))),
		}},
		Clock: clock, Store: watch.Store{Dir: t.TempDir()}, Out: &out, Until: "merged", Deadline: 4 * time.Minute,
	}, numbered(12), numbered(13))
	if code != 0 {
		t.Errorf("code %d", code)
	}
	expect(t, strings.Split(strings.TrimSuffix(out.String(), "\n"), "\n"),
		"[snapshot] pr=https://github.com/o/r/pull/12 state=open ci=0/1 failed=0 review=none merge=clean others=0",
		"[snapshot] pr=https://github.com/o/r/pull/13 state=open ci=0/1 failed=0 review=none merge=clean others=0",
		"[merged] pr=12",
		"[end] pr=12 reason=merged",
		"NEXT: the deadline passed; run with Monitor (timeout_ms 1800000), or, only without a Monitor tool, as a background task: perch pr watch https://github.com/o/r/pull/13 --until merged")
}

func TestAnErrorOfOnePullRequestKeepsTheOthers(t *testing.T) {
	merged := open()
	merged.State = "MERGED"
	clock := &autoClock{now: start}
	var out strings.Builder
	code := watch.Run(context.Background(), watch.Config{
		Client: many{world{clock: clock}, map[int]func(time.Duration) (github.State, error){
			12: func(time.Duration) (github.State, error) {
				return github.State{}, &github.Error{Code: github.CodeNotFound, Message: "gone"}
			},
			13: steps(map[int]github.State{0: open(), 1: merged}),
		}},
		Clock: clock, Store: watch.Store{Dir: t.TempDir()}, Out: &out, Until: "merged", Deadline: time.Hour,
	}, numbered(12), numbered(13))
	if code != 1 || !strings.Contains(out.String(), `[error] pr=12 code=not_found msg="gone"`) ||
		!strings.Contains(out.String(), "[end] pr=13 reason=merged") {
		t.Errorf("got %d:\n%s", code, out.String())
	}
}

func TestASecondWatchOfOnePullRequestIsRefused(t *testing.T) {
	store := watch.Store{Dir: t.TempDir(), Session: "s"}
	release, err := store.Lock(numbered(13).URL)
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	clock := &autoClock{now: start}
	code := watch.Run(context.Background(), watch.Config{
		Client: world{clock, steady(open())}, Clock: clock, Store: store, Out: &out, Until: "checks", Deadline: time.Hour,
	}, numbered(12), numbered(13))
	want := fmt.Sprintf("[error] code=already_watching msg=\"process %d already watches %s\"\nNEXT: do not start it again; "+
		"that run reports this pull request\n", os.Getpid(), numbered(13).URL)
	if code != 1 || out.String() != want {
		t.Errorf("got %d:\n%s", code, out.String())
	}
	release()
	// The refused run must not keep the lock of the first pull request.
	for _, n := range []int{12, 13} {
		again, err := store.Lock(numbered(n).URL)
		if err != nil {
			t.Fatal(err)
		}
		again()
	}
}

func TestALockOfADeadProcessIsIgnored(t *testing.T) {
	store := watch.Store{Dir: t.TempDir()}
	release, err := store.Lock(url)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	entries, _ := os.ReadDir(store.Dir)
	// No process has this ID: it is above the largest one.
	if err := os.WriteFile(store.Dir+"/"+entries[0].Name(), []byte("2147483646"), 0o600); err != nil {
		t.Fatal(err)
	}
	again, err := store.Lock(url)
	if err != nil {
		t.Fatal(err)
	}
	again()
}
