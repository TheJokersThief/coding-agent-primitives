// Package watch follows a pull request and prints one line for each change.
package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/safe"
	"github.com/TheJokersThief/coding-agent-primitives/internal/snapshot"
)

// Values of Config.Until.
const (
	UntilChecks = "checks"
	UntilReview = "review"
	UntilMerged = "merged"
)

const (
	pollEvery   = time.Minute
	settle      = time.Minute     // checks register a short time after a push
	noChecks    = 5 * time.Minute // no check by now means there is none
	safetyEvery = 5 * time.Minute // with events, in case one is lost
	warnAfter   = 2 * time.Minute // without a successful read
	maxQuiet    = 2               // runs with no change before perch says stop
	maxName     = 80              // characters of a check name
	maxURL      = 200             // characters of a check URL
	maxItems    = 10              // review and comment lines in one read
	monitorMS   = "timeout_ms 1800000"
)

// Config is what a run needs.
type Config struct {
	Client   github.Client
	Clock    clock.Clock
	Store    Store
	Out      io.Writer
	Until    string
	Deadline time.Duration
	// Events wakes the watch at once. Without it, the watch only polls.
	Events github.Listener
	// AllAuthors also reports authors that are not trusted.
	AllAuthors bool
	// BotComments also reports the conversation comments of bots.
	BotComments bool
	// BotsCount lets the review of a bot end a review wait.
	BotsCount bool
}

type run struct {
	Config
	pr      github.PR
	saved   saved
	changed bool
	// listening is set while the event stream is open.
	listening bool
	// review is the command that shows the review that ended the wait.
	review string
}

func (r *run) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(r.Out, format+"\n", args...)
}

func (r *run) change(format string, args ...any) {
	r.changed = true
	r.printf(format, args...)
}

// command is the command that continues the watch.
func (r *run) command() string {
	c := "run under Monitor with " + monitorMS + ": perch pr watch " + r.pr.URL
	if r.Until != UntilChecks {
		c += " --until " + r.Until
	}
	for _, flag := range []struct {
		set  bool
		name string
	}{{r.AllAuthors, " --all-authors"}, {r.BotComments, " --bot-comments"}, {r.BotsCount, " --bots-count"}} {
		if flag.set {
			c += flag.name
		}
	}
	return c
}

// Run follows pr until the watch or the run ends, and returns the exit code.
func Run(ctx context.Context, cfg Config, pr github.PR) int {
	r := &run{Config: cfg, pr: pr}
	saved, resumed := cfg.Store.load(pr.URL)
	r.saved = saved
	deadline := cfg.Clock.Now().Add(cfg.Deadline)

	var events <-chan github.Signal
	if cfg.Events != nil {
		listenCtx, stop := context.WithCancel(ctx)
		events = cfg.Events.Listen(listenCtx, pr, cfg.Deadline)
		// Wait for the channel to close, so that no gh process stays.
		defer func(c <-chan github.Signal) {
			stop()
			for range c {
			}
		}(events)
	}

	var failingSince time.Time
	warned, first := false, true
	for {
		state, err := cfg.Client.State(ctx, pr)
		now := cfg.Clock.Now()
		switch {
		case ctx.Err() != nil:
			return 0
		case err != nil:
			e := &github.Error{Code: github.CodeGHFailed, Message: err.Error()}
			errors.As(err, &e)
			if first || e.Permanent() {
				r.printf("[error] code=%s msg=\"%s\"\nNEXT: %s", e.Code, safe.Line(e.Message, 300), github.NextStep(e.Code))
				return 1
			}
			if failingSince.IsZero() {
				failingSince = now
			}
			if !warned && now.Sub(failingSince) >= warnAfter {
				warned = true
				r.printf("[warn] code=disconnected msg=\"%s\"", safe.Line(e.Message, 300))
			}
		default:
			failingSince, warned = time.Time{}, false
			if first {
				r.printf("%s", snapshot.Line(pr, state))
				if !resumed {
					r.baseline(state, now)
				}
				first = false
			}
			reviewed := r.diff(state, now)
			reason := r.end(state, now, reviewed)
			if r.changed {
				r.saved.Quiet = 0
			}
			if reason != "" {
				r.saved.Quiet = 0
				r.finish(reason, state)
				r.store()
				return 0
			}
			r.store()
		}

		if !now.Before(deadline) {
			r.expire()
			r.store()
			return 0
		}
		if !r.sleep(ctx, &events, r.wait(state, now, deadline)) {
			return 0
		}
	}
}

func (r *run) store() {
	if err := r.Store.save(r.pr.URL, r.saved); err != nil {
		r.printf("[warn] code=state_not_saved msg=\"%s\"", safe.Line(err.Error(), 300))
	}
}

// baseline records what was there at the start of a new watch. Failed checks
// are not recorded, so that the first run reports them.
func (r *run) baseline(s github.State, now time.Time) {
	r.saved = saved{
		Head: s.Head, HeadSeen: now, State: s.State, Draft: s.Draft,
		Failed: map[string]bool{}, Reviews: map[string]bool{}, Comments: map[string]bool{},
	}
	for _, v := range s.Reviews {
		r.saved.Reviews[v.ID] = true
	}
	for _, v := range s.Comments {
		r.saved.Comments[v.ID] = true
	}
}

// diff prints the changes since the last read and reports if a person whose
// review counts submitted one.
func (r *run) diff(s github.State, now time.Time) (reviewed bool) {
	if r.saved.Failed == nil {
		r.saved.Failed = map[string]bool{}
	}
	if r.saved.Reviews == nil {
		r.saved.Reviews = map[string]bool{}
	}
	if r.saved.Comments == nil {
		r.saved.Comments = map[string]bool{}
	}
	if s.Head != r.saved.Head {
		r.change("[push] sha=%s", short(s.Head))
		r.saved.Head, r.saved.HeadSeen, r.saved.CIDone = s.Head, now, false
		r.saved.Failed = map[string]bool{}
	}
	if s.State != r.saved.State {
		switch s.State {
		case "MERGED":
			r.change("[merged]")
		case "CLOSED":
			r.change("[closed]")
		default:
			r.change("[state] value=reopened")
		}
		r.saved.State = s.State
	}
	if s.Draft != r.saved.Draft {
		value := "ready"
		if s.Draft {
			value = "draft"
		}
		r.change("[state] value=%s", value)
		r.saved.Draft = s.Draft
	}
	// UNKNOWN means that GitHub did not finish the calculation.
	switch s.Mergeable {
	case "CONFLICTING":
		if !r.saved.Conflict {
			r.change("[conflict]")
			r.saved.Conflict = true
		}
	case "MERGEABLE":
		r.saved.Conflict = false
	}

	for _, c := range s.Checks {
		switch {
		case !c.Done:
			delete(r.saved.Failed, c.ID)
			r.saved.CIDone = false
		case c.Failed && !r.saved.Failed[c.ID]:
			line := fmt.Sprintf("[ci_failed] check=\"%s\" sha=%s", safe.Line(c.Name, maxName), short(s.Head))
			// An external service sets this URL, so only a plain one is shown.
			if u := safe.Line(c.URL, maxURL); u == c.URL && strings.HasPrefix(u, "https://") && !strings.Contains(u, " ") {
				line += " url=" + u
			}
			r.change("%s", line)
			r.saved.Failed[c.ID] = true
			r.saved.CIDone = false
		}
	}
	if !r.saved.CIDone && r.complete(s, now) {
		passed, failed, skipped := 0, 0, 0
		for _, c := range s.Checks {
			switch {
			case c.Failed:
				failed++
			case c.Skipped:
				skipped++
			default:
				passed++
			}
		}
		r.change("[ci_complete] passed=%d failed=%d skipped=%d", passed, failed, skipped)
		r.saved.CIDone = true
	}

	return r.talk(s)
}

// talk prints the new reviews and comments. It reports if a review that ends a
// review wait is among them.
func (r *run) talk(s github.State) (reviewed bool) {
	trusted := snapshot.Trust(s)
	printed, more := 0, 0
	// item prints one line, or counts it for a later read if the read already
	// printed many. A notification with too many lines loses some of them.
	item := func(seen map[string]bool, tag, kind, id string, a github.Author, detail string) (show string) {
		if printed == maxItems {
			more++
			return ""
		}
		seen[id] = true
		printed++
		who := fmt.Sprintf("by=%s assoc=%s", safe.Line(a.Login, maxName), safe.Line(a.Association, maxName))
		if a.Bot {
			who += " bot=true"
		}
		if a.Login == s.Viewer {
			who += " you=true"
		}
		show = r.showCommand(kind, id)
		r.change("[%s] %s%s show=\"%s\"", tag, who, detail, show)
		return show
	}

	for _, v := range s.Reviews {
		if r.saved.Reviews[v.ID] {
			continue
		}
		if !r.AllAuthors && !trusted(v.Author) && v.Author.Login != s.Viewer {
			r.saved.Reviews[v.ID] = true
			continue
		}
		show := item(r.saved.Reviews, "review", "review", v.ID, v.Author,
			fmt.Sprintf(" verdict=%s inline=%d", strings.ToLower(v.Verdict), v.Inline))
		counts := trusted(v.Author) && (r.BotsCount || !v.Author.Bot) &&
			v.Author.Login != s.Viewer && v.Author.Login != s.PRAuthor
		if show != "" && counts {
			reviewed, r.review = true, show
		}
	}
	for _, v := range s.Comments {
		if r.saved.Comments[v.ID] {
			continue
		}
		wakes := r.AllAuthors || trusted(v.Author) || v.Author.Login == s.Viewer
		if v.Author.Bot && !r.BotComments || !wakes {
			r.saved.Comments[v.ID] = true
			continue
		}
		item(r.saved.Comments, "comment", "comment", v.ID, v.Author, "")
	}
	if more > 0 {
		r.change("[more] count=%d", more)
	}
	return reviewed
}

// showCommand is the command that prints the text of a review or comment.
func (r *run) showCommand(kind, id string) string {
	repo := r.pr.Owner + "/" + r.pr.Repo
	if r.pr.Host != "github.com" {
		repo = r.pr.Host + "/" + repo
	}
	return fmt.Sprintf("perch pr show %s/%s -R %s --pr %d", kind, id, repo, r.pr.Number)
}

// complete reports if every check of the head commit has a result. A failure
// is final at once; a success waits until checks had time to register.
func (r *run) complete(s github.State, now time.Time) bool {
	if len(s.Checks) == 0 {
		return false
	}
	failed := false
	for _, c := range s.Checks {
		if !c.Done {
			return false
		}
		failed = failed || c.Failed
	}
	return failed || now.Sub(r.saved.HeadSeen) >= settle
}

// end returns why the watch ends, or "".
func (r *run) end(s github.State, now time.Time, reviewed bool) string {
	switch {
	case s.State == "MERGED":
		return "merged"
	case s.State == "CLOSED":
		return "closed"
	case s.Mergeable == "CONFLICTING":
		return "conflict"
	case r.Until == UntilReview && reviewed:
		return "reviewed"
	case r.Until == UntilChecks && r.complete(s, now):
		return "checks_complete"
	case r.Until == UntilChecks && len(s.Checks) == 0 && now.Sub(r.saved.HeadSeen) >= noChecks:
		return "no_checks"
	}
	return ""
}

func (r *run) finish(reason string, s github.State) {
	if reason == "no_checks" {
		r.printf("[no_checks]")
	}
	r.printf("[end] reason=%s", reason)
	switch {
	case reason == "reviewed":
		r.printf("NEXT: read the review: %s", r.review)
	case reason == "conflict":
		r.printf("NEXT: resolve the merge conflict, push, then %s", r.command())
	case reason == "checks_complete" && anyFailed(s):
		r.printf("NEXT: fix the failed checks, push, then %s", r.command())
	}
}

// expire ends a run at its deadline. The watch continues unless the last runs
// had no change.
func (r *run) expire() {
	if !r.changed {
		r.saved.Quiet++
	}
	if r.saved.Quiet < maxQuiet {
		r.printf("NEXT: the deadline passed; %s", r.command())
		return
	}
	r.saved.Quiet = 0
	waits := map[string]string{UntilChecks: "checks", UntilReview: "a review", UntilMerged: "a merge"}[r.Until]
	r.printf("NEXT: stop: %d runs had no change. Do not run perch again. Tell the user that the pull request still waits for: %s", maxQuiet, waits)
}

// sleep waits for a signal or for d. It returns false if ctx ended.
func (r *run) sleep(ctx context.Context, events *<-chan github.Signal, d time.Duration) bool {
	timer := r.Clock.After(d)
	for {
		select {
		case <-ctx.Done():
			return false
		case <-timer:
			return true
		case signal, ok := <-*events:
			if !ok {
				// A closed channel is always ready, so stop reading it.
				*events, r.listening = nil, false
				continue
			}
			r.signal(signal)
			// One read covers all the signals that already arrived.
			for len(*events) > 0 {
				r.signal(<-*events)
			}
			return true
		}
	}
}

func (r *run) signal(s github.Signal) {
	switch {
	case s.Attached:
		r.listening = true
	case s.Fallback != "":
		r.listening = false
		if r.saved.Polling != s.Fallback {
			r.printf("[polling] reason=%s", s.Fallback)
			r.saved.Polling = s.Fallback
			r.store()
		}
	}
}

// wait is the time to the next read: the next poll, or sooner if a timer or
// the deadline is due first.
func (r *run) wait(s github.State, now, deadline time.Time) time.Duration {
	every := pollEvery
	if r.listening && !pendingStatus(s) {
		every = safetyEvery
	}
	d := min(every, deadline.Sub(now))
	for _, at := range []time.Time{r.saved.HeadSeen.Add(settle), r.saved.HeadSeen.Add(noChecks)} {
		if at.After(now) {
			d = min(d, at.Sub(now))
		}
	}
	return d
}

// pendingStatus reports a commit status without a result. GitHub sends no
// event for commit statuses.
func pendingStatus(s github.State) bool {
	for _, c := range s.Checks {
		if c.Status && !c.Done {
			return true
		}
	}
	return false
}

func anyFailed(s github.State) bool {
	for _, c := range s.Checks {
		if c.Failed {
			return true
		}
	}
	return false
}

func short(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
