package github

import (
	"bufio"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Signal is news from the event stream of a pull request. An event carries no
// detail, so every signal without a Fallback means "read the pull request".
type Signal struct {
	// Attached is set when the stream opens. Earlier changes are not replayed.
	Attached bool
	// Fallback says why there are no events. It is the last signal.
	Fallback string
}

// Listener wakes a watch when a pull request changes.
type Listener interface {
	// Listen sends signals until ctx ends or for passes, then closes the
	// channel.
	Listen(ctx context.Context, pr PR, duration time.Duration) <-chan Signal
}

// Reasons for a Fallback.
const (
	FallbackGHES     = "ghes"
	FallbackOldGH    = "old_gh"
	FallbackNoAccess = "no_access"
	FallbackLimit    = "subscription_limit"
	FallbackRejected = "events_rejected"
	FallbackFailed   = "events_failed"
)

var eventTypes = []string{
	"review.submitted", "comment.created", "state.changed", "head.changed",
	"merge_conflict", "check_suite.status.changed",
}

// A stream that worked and then stopped is started again this many times.
const maxRestarts = 2

// Listen implements Listener with gh event listen. It never deletes a
// subscription, because other processes can use the same one.
func (g *GH) Listen(ctx context.Context, pr PR, duration time.Duration) <-chan Signal {
	out := make(chan Signal, 16)
	send := func(s Signal) {
		select {
		case out <- s:
		case <-ctx.Done():
		}
	}
	go func() {
		defer close(out)
		if pr.Host != "github.com" {
			send(Signal{Fallback: FallbackGHES})
			return
		}
		end := time.Now().Add(duration)
		for restarts := 0; ; restarts++ {
			attached, reason := listenOnce(ctx, pr, time.Until(end), send)
			switch {
			case reason == "" || ctx.Err() != nil:
				return
			case !attached || restarts >= maxRestarts:
				send(Signal{Fallback: reason})
				return
			}
			select {
			case <-ctx.Done():
				return
			case <-time.After(g.retryDelay()):
			}
		}
	}()
	return out
}

func (g *GH) retryDelay() time.Duration {
	if g.RetryDelay > 0 {
		return g.RetryDelay
	}
	return time.Minute
}

// listenOnce runs one gh process. It returns "" when gh reached its timeout.
func listenOnce(ctx context.Context, pr PR, duration time.Duration, send func(Signal)) (attached bool, reason string) {
	types := make([]string, len(eventTypes))
	for i, t := range eventTypes {
		types[i] = "com.github.pull_request." + t + ".v1"
	}
	seconds := max(1, int((duration+time.Second-1)/time.Second))
	cmd := exec.CommandContext(ctx, "gh", "event", "listen", "--resource", pr.URL, "--follow",
		"--timeout", strconv.Itoa(seconds)+"s", "--event", strings.Join(types, ","))
	cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
	cmd.WaitDelay = time.Second

	stdout, stderr := io.Pipe()
	errOut, errIn := io.Pipe()
	cmd.Stdout, cmd.Stderr = stderr, errIn
	if err := cmd.Start(); err != nil {
		return false, FallbackFailed
	}

	var readers sync.WaitGroup
	var messages strings.Builder
	readers.Add(2)
	go func() {
		defer readers.Done()
		lines := bufio.NewScanner(stdout)
		for lines.Scan() {
			send(Signal{})
		}
		_, _ = io.Copy(io.Discard, stdout)
	}()
	go func() {
		defer readers.Done()
		lines := bufio.NewScanner(errOut)
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), "Listening for events") {
				attached = true
				send(Signal{Attached: true})
				continue
			}
			if messages.Len() < 4096 {
				messages.WriteString(lines.Text() + "\n")
			}
		}
		_, _ = io.Copy(io.Discard, errOut)
	}()

	err := cmd.Wait()
	_ = stderr.Close()
	_ = errIn.Close()
	readers.Wait()

	var exit *exec.ExitError
	if errors.As(err, &exit) && exit.ExitCode() == 8 {
		return attached, ""
	}
	return attached, fallbackReason(messages.String())
}

func fallbackReason(stderr string) string {
	switch {
	case strings.Contains(stderr, `unknown command "event"`), strings.Contains(stderr, "unknown flag"):
		return FallbackOldGH
	case strings.Contains(stderr, "HTTP 403"):
		return FallbackNoAccess
	case strings.Contains(stderr, "Subscription limit"):
		return FallbackLimit
	case strings.Contains(stderr, "HTTP 422"), strings.Contains(stderr, "invalid event type"):
		return FallbackRejected
	}
	return FallbackFailed
}
