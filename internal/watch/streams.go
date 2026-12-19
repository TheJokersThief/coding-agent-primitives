package watch

import (
	"context"
	"sync"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
)

type news struct {
	url    string
	signal github.Signal
}

// streams joins the event streams of the pull requests of a run.
type streams struct {
	all     chan news
	cancel  map[string]context.CancelFunc
	forward sync.WaitGroup
}

func newStreams(ctx context.Context, cfg Config, prs []github.PR) *streams {
	s := &streams{all: make(chan news, 16*len(prs)), cancel: map[string]context.CancelFunc{}}
	if cfg.Events == nil {
		return s
	}
	for _, pr := range prs {
		listenCtx, cancel := context.WithCancel(ctx)
		s.cancel[pr.URL] = cancel
		signals := cfg.Events.Listen(listenCtx, pr, cfg.Deadline)
		s.forward.Add(1)
		go func() {
			defer s.forward.Done()
			for signal := range signals {
				select {
				case s.all <- news{pr.URL, signal}:
				case <-listenCtx.Done():
				}
			}
		}()
	}
	return s
}

func (s *streams) stop(url string) {
	if cancel := s.cancel[url]; cancel != nil {
		cancel()
	}
}

// close waits for every stream to end, so that no gh process stays.
func (s *streams) close() {
	for _, cancel := range s.cancel {
		cancel()
	}
	s.forward.Wait()
}

// sleep waits for a signal or for the timer. It returns false if ctx ended.
func (s *streams) sleep(ctx context.Context, timer <-chan time.Time, active []*tracked) bool {
	// deliver reports if the news is for a pull request that is still watched.
	deliver := func(n news) bool {
		for _, t := range active {
			if t.pr.URL == n.url {
				t.signal(n.signal)
				return true
			}
		}
		return false
	}
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer:
			return true
		case n := <-s.all:
			wake := deliver(n)
			// One read covers all the signals that already arrived.
			for len(s.all) > 0 {
				wake = deliver(<-s.all) || wake
			}
			if wake {
				return true
			}
		}
	}
}
