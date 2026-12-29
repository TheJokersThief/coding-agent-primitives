// Package watch follows a pull request and prints one line for each change.
package watch

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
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
	// Stack is set if the pull requests came from --stack.
	Stack bool
	// Events wakes the watch at once. Without it, the watch only polls.
	Events github.Listener
	// AllAuthors also reports authors that are not trusted.
	AllAuthors bool
	// BotComments also reports the conversation comments of bots.
	BotComments bool
	// BotsCount lets the review of a bot end a review wait.
	BotsCount bool
	// Session is the ID from --session. The command that continues the watch
	// repeats it.
	Session string
}

// run is what one run holds for all its pull requests.
type run struct {
	Config
	changed bool
}

// tracked is the watch of one pull request within a run.
type tracked struct {
	*run
	pr    github.PR
	saved saved
	// resumed is set if an earlier run saved state, and read after the first
	// successful read of this run.
	resumed, read bool
	// state is the last successful read.
	state        github.State
	failingSince time.Time
	warned       bool
	// listening is set while the event stream is open.
	listening bool
	// review is the command that shows the review that ended the wait.
	review string
}

func (r *run) printf(format string, args ...any) {
	_, _ = fmt.Fprintf(r.Out, format+"\n", args...)
}

// line prints a line about this pull request.
func (t *tracked) line(tag, format string, args ...any) {
	if format != "" {
		format = " " + format
	}
	t.printf("[%s] pr=%d"+format, append([]any{tag, t.pr.Number}, args...)...)
}

func (t *tracked) change(tag, format string, args ...any) {
	t.changed = true
	t.line(tag, format, args...)
}

// command is the command that continues the watch.
func (r *run) command(prs ...github.PR) string {
	c := "run with Monitor (" + monitorMS + "), or, only without a Monitor tool, as a background task: perch pr watch"
	for _, pr := range prs {
		c += " " + pr.URL
	}
	if r.Stack {
		c += " --stack"
	}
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
	if r.Session != "" {
		c += " --session " + r.Session
	}
	return c
}

// Run follows the pull requests until each watch ends or the run ends, and
// returns the exit code.
func Run(ctx context.Context, cfg Config, prs ...github.PR) int {
	r := &run{Config: cfg}

	// Take all the locks before the first line, so that a refused run does
	// nothing.
	release := map[string]func(){}
	defer func() {
		for _, unlock := range release {
			unlock()
		}
	}()
	for _, pr := range prs {
		unlock, err := cfg.Store.Lock(pr.URL)
		var locked *Locked
		switch {
		case errors.As(err, &locked):
			r.printf("[error] code=already_watching msg=\"%s\"\nNEXT: do not start it again; that run reports this pull request",
				safe.Line(err.Error(), 300))
			return 1
		case err != nil:
			r.printf("[error] code=state_not_saved msg=\"%s\"\nNEXT: set PERCH_STATE_DIR to a directory that you can write",
				safe.Line(err.Error(), 300))
			return 1
		}
		release[pr.URL] = unlock
	}

	streams := newStreams(ctx, cfg, prs)
	defer streams.close()

	deadline := cfg.Clock.Now().Add(cfg.Deadline)
	active := make([]*tracked, len(prs))
	for i, pr := range prs {
		saved, resumed := cfg.Store.load(pr.URL)
		active[i] = &tracked{run: r, pr: pr, saved: saved, resumed: resumed}
	}

	code := 0
	for {
		// One end of a watch releases its lock at once, so that the agent can
		// watch that pull request again while this run continues.
		keep := active[:0]
		for _, t := range active {
			ended, failed := t.step(ctx)
			if ctx.Err() != nil {
				return code
			}
			if failed {
				code = 1
			}
			if ended || failed {
				streams.stop(t.pr.URL)
				release[t.pr.URL]()
				delete(release, t.pr.URL)
				continue
			}
			keep = append(keep, t)
		}
		active = keep
		if len(active) == 0 {
			return code
		}

		now := cfg.Clock.Now()
		if !now.Before(deadline) {
			r.expire(active)
			return code
		}
		wait := deadline.Sub(now)
		for _, t := range active {
			wait = min(wait, t.wait(now))
		}
		if !streams.sleep(ctx, cfg.Clock.After(wait), active) {
			return code
		}
	}
}

// step reads the pull request and prints what changed. ended and failed say
// that there is nothing more to watch.
func (t *tracked) step(ctx context.Context) (ended, failed bool) {
	state, err := t.Client.State(ctx, t.pr)
	now := t.Clock.Now()
	if ctx.Err() != nil {
		return false, false
	}
	if err != nil {
		e := &github.Error{Code: github.CodeGHFailed, Message: err.Error()}
		errors.As(err, &e)
		if !t.read || e.Permanent() {
			t.line("error", "code=%s msg=\"%s\"", e.Code, safe.Line(e.Message, 300))
			t.printf("NEXT: %s", github.NextStep(e.Code))
			return false, true
		}
		if t.failingSince.IsZero() {
			t.failingSince = now
		}
		if !t.warned && now.Sub(t.failingSince) >= warnAfter {
			t.warned = true
			t.line("warn", "code=disconnected msg=\"%s\"", safe.Line(e.Message, 300))
		}
		return false, false
	}

	t.failingSince, t.warned, t.state = time.Time{}, false, state
	if !t.read {
		t.printf("%s", snapshot.Line(t.pr, state))
		if !t.resumed {
			t.baseline(state, now)
		}
		t.read = true
	}
	reviewed := t.diff(state, now)
	reason := t.end(state, now, reviewed)
	if t.changed || reason != "" {
		t.saved.Quiet = 0
	}
	if reason != "" {
		t.finish(reason, state)
	}
	t.store()
	return reason != "", false
}

func (t *tracked) store() {
	if err := t.Store.save(t.pr.URL, t.saved); err != nil {
		t.line("warn", "code=state_not_saved msg=\"%s\"", safe.Line(err.Error(), 300))
	}
}

// baseline records what was there at the start of a new watch. Failed checks
// are not recorded, so that the first run reports them.
func (t *tracked) baseline(s github.State, now time.Time) {
	t.saved = saved{
		Head: s.Head, HeadSeen: now, State: s.State, Draft: s.Draft,
		Failed: map[string]bool{}, Reviews: map[string]bool{}, Comments: map[string]bool{},
	}
	for _, v := range s.Reviews {
		t.saved.Reviews[v.ID] = true
	}
	for _, v := range s.Comments {
		t.saved.Comments[v.ID] = true
	}
}

// diff prints the changes since the last read and reports if a person whose
// review counts submitted one.
func (t *tracked) diff(s github.State, now time.Time) (reviewed bool) {
	t.ensureMaps()
	t.diffHead(s, now)
	t.diffState(s)
	t.diffConflict(s)
	t.diffChecks(s, now)
	return t.talk(s)
}

// ensureMaps covers a saved file that lacks a list.
func (t *tracked) ensureMaps() {
	if t.saved.Failed == nil {
		t.saved.Failed = map[string]bool{}
	}
	if t.saved.Reviews == nil {
		t.saved.Reviews = map[string]bool{}
	}
	if t.saved.Comments == nil {
		t.saved.Comments = map[string]bool{}
	}
}

func (t *tracked) diffHead(s github.State, now time.Time) {
	if s.Head == t.saved.Head {
		return
	}
	t.change("push", "sha=%s", short(s.Head))
	t.saved.Head, t.saved.HeadSeen, t.saved.CIDone = s.Head, now, false
	t.saved.Failed = map[string]bool{}
}

// diffState reports a merge, a close, a reopen and a change of the draft flag.
func (t *tracked) diffState(s github.State) {
	if s.State != t.saved.State {
		switch s.State {
		case "MERGED":
			t.change("merged", "")
		case "CLOSED":
			t.change("closed", "")
		default:
			t.change("state", "value=reopened")
		}
		t.saved.State = s.State
	}
	if s.Draft != t.saved.Draft {
		value := "ready"
		if s.Draft {
			value = "draft"
		}
		t.change("state", "value=%s", value)
		t.saved.Draft = s.Draft
	}
}

func (t *tracked) diffConflict(s github.State) {
	// UNKNOWN means that GitHub did not finish the calculation.
	switch s.Mergeable {
	case "CONFLICTING":
		if !t.saved.Conflict {
			t.change("conflict", "")
			t.saved.Conflict = true
		}
	case "MERGEABLE":
		t.saved.Conflict = false
	}
}

// diffChecks reports each new failure, then the result once all checks ended.
func (t *tracked) diffChecks(s github.State, now time.Time) {
	for _, c := range s.Checks {
		switch {
		case !c.Done:
			delete(t.saved.Failed, c.ID)
			t.saved.CIDone = false
		case c.Failed && !t.saved.Failed[c.ID]:
			t.ciFailed(c, s.Head)
		}
	}
	if !t.saved.CIDone && t.complete(s, now) {
		t.ciComplete(s.Checks)
	}
}

func (t *tracked) ciFailed(c github.Check, head string) {
	line := fmt.Sprintf("check=\"%s\" sha=%s", safe.Line(c.Name, maxName), short(head))
	// An external service sets this URL, so only a plain one is shown.
	if u := safe.Line(c.URL, maxURL); u == c.URL && strings.HasPrefix(u, "https://") && !strings.Contains(u, " ") {
		line += " url=" + u
	}
	t.change("ci_failed", "%s", line)
	t.saved.Failed[c.ID] = true
	t.saved.CIDone = false
}

func (t *tracked) ciComplete(checks []github.Check) {
	passed, failed, skipped := 0, 0, 0
	for _, c := range checks {
		switch {
		case c.Failed:
			failed++
		case c.Skipped:
			skipped++
		default:
			passed++
		}
	}
	t.change("ci_complete", "passed=%d failed=%d skipped=%d", passed, failed, skipped)
	t.saved.CIDone = true
}

// talk prints the new reviews and comments. It reports if a review that ends a
// review wait is among them.
func (t *tracked) talk(s github.State) (reviewed bool) {
	trusted := snapshot.Trust(s)
	printed, more := 0, 0
	// item prints one line, or counts it for a later read if the read already
	// printed many. A notification with too many lines loses some of them.
	item := func(seen map[string]bool, kind, id string, a github.Author, detail string) (show string) {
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
		show = t.showCommand(kind, id)
		t.change(kind, "%s%s show=\"%s\"", who, detail, show)
		return show
	}

	for _, v := range s.Reviews {
		if t.saved.Reviews[v.ID] {
			continue
		}
		if !t.AllAuthors && !trusted(v.Author) && v.Author.Login != s.Viewer {
			t.saved.Reviews[v.ID] = true
			continue
		}
		show := item(t.saved.Reviews, "review", v.ID, v.Author,
			fmt.Sprintf(" verdict=%s inline=%d", strings.ToLower(v.Verdict), v.Inline))
		counts := trusted(v.Author) && (t.BotsCount || !v.Author.Bot) &&
			v.Author.Login != s.Viewer && v.Author.Login != s.PRAuthor
		if show != "" && counts {
			reviewed, t.review = true, show
		}
	}
	for _, v := range s.Comments {
		if t.saved.Comments[v.ID] {
			continue
		}
		wakes := t.AllAuthors || trusted(v.Author) || v.Author.Login == s.Viewer
		if v.Author.Bot && !t.BotComments || !wakes {
			t.saved.Comments[v.ID] = true
			continue
		}
		item(t.saved.Comments, "comment", v.ID, v.Author, "")
	}
	if more > 0 {
		t.change("more", "count=%d", more)
	}
	return reviewed
}

// showCommand is the command that prints the text of a review or comment.
func (t *tracked) showCommand(kind, id string) string {
	repo := t.pr.Owner + "/" + t.pr.Repo
	if t.pr.Host != "github.com" {
		repo = t.pr.Host + "/" + repo
	}
	return fmt.Sprintf("perch pr show %s/%s -R %s --pr %d", kind, id, repo, t.pr.Number)
}

// complete reports if every check of the head commit has a result. A failure
// is final at once; a success waits until checks had time to register.
func (t *tracked) complete(s github.State, now time.Time) bool {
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
	return failed || now.Sub(t.saved.HeadSeen) >= settle
}

// end returns why the watch ends, or "".
func (t *tracked) end(s github.State, now time.Time, reviewed bool) string {
	switch {
	case s.State == "MERGED":
		return "merged"
	case s.State == "CLOSED":
		return "closed"
	case s.Mergeable == "CONFLICTING":
		return "conflict"
	case t.Until == UntilReview && reviewed:
		return "reviewed"
	case t.Until == UntilChecks && t.complete(s, now):
		return "checks_complete"
	case t.Until == UntilChecks && len(s.Checks) == 0 && now.Sub(t.saved.HeadSeen) >= noChecks:
		return "no_checks"
	}
	return ""
}

func (t *tracked) finish(reason string, s github.State) {
	if reason == "no_checks" {
		t.line("no_checks", "")
	}
	t.line("end", "reason=%s", reason)
	switch {
	case reason == "reviewed":
		t.printf("NEXT: read the review: %s", t.review)
	case reason == "conflict":
		t.printf("NEXT: resolve the merge conflict, push, then %s", t.command(t.pr))
	case reason == "checks_complete" && anyFailed(s):
		t.printf("NEXT: fix the failed checks, push, then %s", t.command(t.pr))
	}
}

// expire ends a run at its deadline. The watches continue unless the last
// runs had no change on any pull request.
func (r *run) expire(active []*tracked) {
	quiet := 0
	for _, t := range active {
		quiet = max(quiet, t.saved.Quiet)
	}
	if !r.changed {
		quiet++
	} else {
		quiet = 0
	}
	stop := quiet >= maxQuiet
	if stop {
		quiet = 0 // a run that the user asks for starts to count again
	}
	prs := make([]github.PR, len(active))
	numbers := make([]string, len(active))
	for i, t := range active {
		prs[i], numbers[i] = t.pr, strconv.Itoa(t.pr.Number)
		t.saved.Quiet = quiet
		t.store()
	}
	if !stop {
		r.printf("NEXT: the deadline passed; %s", r.command(prs...))
		return
	}
	waits := map[string]string{UntilChecks: "checks", UntilReview: "a review", UntilMerged: "a merge"}[r.Until]
	r.printf("NEXT: stop: %d runs had no change. Do not run perch again. Tell the user that pull request %s still waits for: %s",
		maxQuiet, strings.Join(numbers, ", "), waits)
}

func (t *tracked) signal(s github.Signal) {
	switch {
	case s.Attached:
		t.listening = true
	case s.Fallback != "":
		t.listening = false
		if t.saved.Polling != s.Fallback {
			t.line("polling", "reason=%s", s.Fallback)
			t.saved.Polling = s.Fallback
			t.store()
		}
	}
}

// wait is the time to the next read: the next poll, or sooner if a timer is
// due first.
func (t *tracked) wait(now time.Time) time.Duration {
	d := pollEvery
	if t.listening && !pendingStatus(t.state) {
		d = safetyEvery
	}
	for _, at := range []time.Time{t.saved.HeadSeen.Add(settle), t.saved.HeadSeen.Add(noChecks)} {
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
