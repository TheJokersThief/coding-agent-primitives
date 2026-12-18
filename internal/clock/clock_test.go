package clock_test

import (
	"testing"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
)

func TestFakeFiresOnlyWhenTimeIsDue(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var c clock.Clock = clock.NewFake(start)
	fake := c.(*clock.Fake)
	due := c.After(time.Minute)

	fake.Advance(59 * time.Second)
	select {
	case <-due:
		t.Fatal("fired early")
	default:
	}
	fake.Advance(time.Second)
	if got := <-due; !got.Equal(start.Add(time.Minute)) || !c.Now().Equal(got) {
		t.Errorf("got %v", got)
	}
}
