package watch_test

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

type listener chan github.Signal

// Listen closes the channel when the run ends, as a Listener must.
func (l listener) Listen(ctx context.Context, _ github.PR, _ time.Duration) <-chan github.Signal {
	go func() {
		<-ctx.Done()
		close(l)
	}()
	return l
}

// stoppedClock never reaches a timer, so only signals wake the watch.
type stoppedClock struct{}

func (stoppedClock) Now() time.Time                       { return start }
func (stoppedClock) After(time.Duration) <-chan time.Time { return nil }

type scripted struct {
	world
	reads   *int
	signals listener
	states  []github.State
}

// State returns the next state and sends the signal for the one after it.
func (s scripted) State(context.Context, github.PR) (github.State, error) {
	state := s.states[*s.reads]
	*s.reads++
	if *s.reads < len(s.states) {
		s.signals <- github.Signal{}
	}
	return state, nil
}

func TestASignalReadsThePullRequestAgain(t *testing.T) {
	draft := open(check("test", ""))
	draft.Draft = true
	merged := open(check("test", ""))
	merged.State = "MERGED"
	signals := make(listener, 16)
	var out strings.Builder
	reads := 0
	watch.Run(context.Background(), watch.Config{
		Client: scripted{reads: &reads, signals: signals, states: []github.State{open(check("test", "")), draft, merged}},
		Events: signals, Clock: stoppedClock{}, Store: watch.Store{Dir: t.TempDir()}, Out: &out,
		Until: "merged", Deadline: time.Hour,
	}, github.PR{URL: url})
	if reads != 3 || !strings.Contains(out.String(), "[state] value=draft\n[merged]\n") {
		t.Errorf("%d reads:\n%s", reads, out.String())
	}
}

// waits records how long the watch wanted to sleep.
type waits struct {
	autoClock
	got []time.Duration
}

func (w *waits) After(d time.Duration) <-chan time.Time {
	w.got = append(w.got, d)
	return w.autoClock.After(d)
}

func watchWith(t *testing.T, signal github.Signal, store watch.Store, state github.State) ([]time.Duration, string) {
	t.Helper()
	signals := make(listener, 1)
	signals <- signal
	clock := &waits{autoClock: autoClock{now: start}}
	var out strings.Builder
	watch.Run(context.Background(), watch.Config{
		Client: world{&clock.autoClock, func(time.Duration) (github.State, error) { return state, nil }},
		Events: signals, Clock: clock, Store: store, Out: &out, Until: "merged", Deadline: 29 * time.Minute,
	}, github.PR{URL: url})
	return clock.got, out.String()
}

func TestReadsAreRareWithEventsAndEveryMinuteWithout(t *testing.T) {
	pending := open(check("test", ""))
	got, _ := watchWith(t, github.Signal{Attached: true}, watch.Store{Dir: t.TempDir()}, pending)
	if !slices.Contains(got, 5*time.Minute) {
		t.Errorf("no long wait with events: %v", got)
	}

	// A commit status sends no event.
	status := open(github.Check{ID: "s", Name: "s", Status: true})
	got, _ = watchWith(t, github.Signal{Attached: true}, watch.Store{Dir: t.TempDir()}, status)
	if slices.Contains(got[len(got)/2:len(got)-1], 5*time.Minute) {
		t.Errorf("long wait with a pending status: %v", got)
	}

	got, _ = watchWith(t, github.Signal{Fallback: "no_access"}, watch.Store{Dir: t.TempDir()}, pending)
	if slices.Contains(got, 5*time.Minute) {
		t.Errorf("long wait without events: %v", got)
	}
}

func TestPollingIsSaidOneTimeForAWatch(t *testing.T) {
	store := watch.Store{Dir: t.TempDir()}
	pending := open(check("test", ""))
	_, first := watchWith(t, github.Signal{Fallback: "no_access"}, store, pending)
	_, second := watchWith(t, github.Signal{Fallback: "no_access"}, store, pending)
	if strings.Count(first, "[polling] reason=no_access\n") != 1 || strings.Contains(second, "[polling]") {
		t.Errorf("first:\n%s\nsecond:\n%s", first, second)
	}
}
