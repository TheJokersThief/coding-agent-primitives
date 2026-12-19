package github

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// GH is a Client that runs the gh CLI, so that perch uses its login and host
// configuration.
type GH struct {
	// Run runs gh and returns stdout.
	Run func(ctx context.Context, args ...string) ([]byte, error)
	// RetryDelay is the wait before a lost event stream starts again.
	RetryDelay time.Duration
}

// New returns a GH that runs the gh on PATH.
func New() *GH { return &GH{Run: run} }

func run(ctx context.Context, args ...string) ([]byte, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, "gh", args...)
	// gh writes hints to stderr, so only stdout is data.
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if err != nil && ctx.Err() != nil {
		return nil, &Error{Code: CodeGHFailed, Message: "gh was interrupted: " + ctx.Err().Error()}
	}
	var exit *exec.ExitError
	switch {
	case err == nil:
		return stdout.Bytes(), nil
	case errors.Is(err, exec.ErrNotFound):
		return nil, &Error{Code: CodeGHMissing, Message: "gh is not on PATH"}
	case errors.As(err, &exit):
		return nil, classify(exit.ExitCode(), stderr.String())
	}
	return nil, &Error{Code: CodeGHFailed, Message: err.Error()}
}

// classify gives a failed gh call a code. gh exits 1 for most failures, so the
// text on stderr is the only way to tell them apart.
func classify(exit int, stderr string) error {
	code := CodeGHFailed
	switch {
	case exit == 4, strings.Contains(stderr, "HTTP 401"), strings.Contains(stderr, "gh auth login"):
		code = CodeAuth
	case strings.Contains(stderr, "Could not resolve to"), strings.Contains(stderr, "no pull requests found"),
		strings.Contains(stderr, "HTTP 404"):
		code = CodeNotFound
	}
	return &Error{Code: code, Message: strings.TrimSpace(stderr)}
}

// Resolve implements Client.
func (g *GH) Resolve(ctx context.Context, arg, repo string) (PR, error) {
	args := []string{"pr", "view", "--json", "number,url"}
	if repo != "" {
		args = append(args, "-R", repo)
	}
	if arg != "" {
		args = append(args, "--", arg)
	}
	out, err := g.Run(ctx, args...)
	if err != nil {
		return PR{}, err
	}
	var view struct {
		Number int    `json:"number"`
		URL    string `json:"url"`
	}
	if err := json.Unmarshal(out, &view); err != nil {
		return PR{}, unreadable(err)
	}
	u, err := url.Parse(view.URL)
	if err != nil {
		return PR{}, unreadable(err)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 {
		return PR{}, unreadable(fmt.Errorf("unexpected URL %q", view.URL))
	}
	return PR{URL: view.URL, Host: u.Host, Owner: parts[0], Repo: parts[1], Number: view.Number}, nil
}

func unreadable(err error) error {
	return &Error{Code: CodeGHFailed, Message: "cannot read the gh output: " + err.Error()}
}

type connection[T any] struct {
	PageInfo struct {
		HasNextPage bool
		EndCursor   string
	}
	Nodes []T
}

type actor struct {
	AuthorAssociation string
	// Author is null for a deleted account.
	Author *struct {
		Typename string `json:"__typename"`
		Login    string
	}
}

func (a actor) author() Author {
	out := Author{Association: a.AuthorAssociation}
	if a.Author != nil {
		out.Login, out.Bot = a.Author.Login, a.Author.Typename == "Bot"
	}
	return out
}

type checkNode struct {
	Typename                 string `json:"__typename"`
	Name, Status, Conclusion string // CheckRun
	StartedAt, DetailsURL    string // CheckRun
	TargetURL                string // StatusContext
	CheckSuite               *struct {
		WorkflowRun *struct {
			Event    string
			Workflow struct{ Name string }
		}
	}
	Context, State string // StatusContext
}

// key is the same for each run of one check.
func (n checkNode) key() [4]string {
	k := [4]string{n.Typename, n.Name + n.Context}
	if n.CheckSuite != nil && n.CheckSuite.WorkflowRun != nil {
		k[2], k[3] = n.CheckSuite.WorkflowRun.Workflow.Name, n.CheckSuite.WorkflowRun.Event
	}
	return k
}

// newest keeps the latest run of each check. A run that a later one replaced,
// for example a cancelled run, stays in the rollup of the commit.
func newest(nodes []checkNode) []Check {
	latest := map[[4]string]int{}
	var kept []checkNode
	for _, n := range nodes {
		i, seen := latest[n.key()]
		switch {
		case !seen:
			latest[n.key()] = len(kept)
			kept = append(kept, n)
		case n.StartedAt > kept[i].StartedAt: // RFC 3339 in UTC sorts as text.
			kept[i] = n
		}
	}
	var checks []Check
	for _, n := range kept {
		checks = append(checks, n.check())
	}
	return checks
}

func (n checkNode) check() Check {
	k := n.key()
	if n.Typename == "StatusContext" {
		return Check{
			ID:     strings.Join(k[:], "\x00"),
			Name:   n.Context,
			URL:    n.TargetURL,
			Status: true,
			Done:   n.State != "PENDING" && n.State != "EXPECTED",
			Failed: n.State == "FAILURE" || n.State == "ERROR",
		}
	}
	c := Check{ID: strings.Join(k[:], "\x00"), Name: n.Name, URL: n.DetailsURL, Done: n.Status == "COMPLETED"}
	switch n.Conclusion {
	case "SKIPPED", "NEUTRAL":
		c.Skipped = true
	case "FAILURE", "TIMED_OUT", "CANCELLED", "STARTUP_FAILURE", "ACTION_REQUIRED", "STALE":
		c.Failed = true
	}
	return c
}

type response struct {
	Data struct {
		Viewer     struct{ Login string }
		Repository struct {
			PullRequest pullRequestPage
		}
	}
}

type pullRequestPage struct {
	State, Mergeable string
	IsDraft          bool
	HeadRefOid       string
	Author           *struct{ Login string }
	Commits          struct {
		Nodes []struct {
			Commit struct {
				OID               string
				StatusCheckRollup *struct{ Contexts connection[checkNode] }
			}
		}
	}
	Reviews connection[struct {
		actor
		FullDatabaseID            string
		Comments                  struct{ TotalCount int }
		State                     string
		AuthorCanPushToRepository bool
	}]
	Comments connection[struct {
		actor
		FullDatabaseID string
	}]
}

// maxReadRestarts stops a read of a head that does not stay the same.
const maxReadRestarts = 3

// State implements Client. It reads until the checks, reviews and comments
// have no next page.
func (g *GH) State(ctx context.Context, pr PR) (State, error) {
	var read stateRead
	restarts := 0
	for !read.done() {
		out, err := g.Run(ctx, read.args(pr)...)
		if err != nil {
			return State{}, err
		}
		var r response
		if err := json.Unmarshal(out, &r); err != nil {
			return State{}, unreadable(err)
		}
		if !read.add(r.Data.Repository.PullRequest, r.Data.Viewer.Login) {
			// A push between two pages makes the earlier pages, and the
			// cursors, belong to the old commit. So start again.
			if restarts++; restarts > maxReadRestarts {
				return State{}, &Error{Code: CodeGHFailed, Message: "the head commit changed during each read"}
			}
			read = stateRead{}
		}
	}
	read.state.Checks = newest(read.checkNodes)
	return read.state, nil
}

// cursor is the position in one paginated list. The zero value is the start.
type cursor struct {
	after string
	done  bool
}

// stateRead collects the pages of one pull request.
type stateRead struct {
	state                     State
	checkNodes                []checkNode
	checks, reviews, comments cursor
}

func (s *stateRead) done() bool { return s.checks.done && s.reviews.done && s.comments.done }

// args asks for the next page of each list that has one.
func (s *stateRead) args(pr PR) []string {
	args := []string{"api", "graphql", "--hostname", pr.Host,
		"-f", "query=" + stateQuery,
		"-f", "owner=" + pr.Owner, "-f", "repo=" + pr.Repo,
		"-F", "number=" + strconv.Itoa(pr.Number),
		"-F", "needChecks=" + strconv.FormatBool(!s.checks.done),
		"-F", "needReviews=" + strconv.FormatBool(!s.reviews.done),
		"-F", "needComments=" + strconv.FormatBool(!s.comments.done),
	}
	for _, list := range []struct {
		name string
		cursor
	}{{"checks", s.checks}, {"reviews", s.reviews}, {"comments", s.comments}} {
		if list.after != "" {
			args = append(args, "-f", list.name+"="+list.after)
		}
	}
	return args
}

// add takes one page. It returns false, and takes nothing, if the head commit
// changed since the first page.
func (s *stateRead) add(p pullRequestPage, viewer string) bool {
	if s.state.Head != "" && p.HeadRefOid != s.state.Head {
		return false
	}
	s.state.State, s.state.Mergeable = p.State, p.Mergeable
	s.state.Draft, s.state.Head, s.state.Viewer = p.IsDraft, p.HeadRefOid, viewer
	if p.Author != nil {
		s.state.PRAuthor = p.Author.Login
	}
	s.addChecks(p)
	s.addReviews(p)
	s.addComments(p)
	return true
}

func (s *stateRead) addChecks(p pullRequestPage) {
	if s.checks.done {
		return
	}
	s.checks.done = true
	n := p.Commits.Nodes
	if len(n) == 0 || n[0].Commit.StatusCheckRollup == nil {
		return
	}
	page := n[0].Commit.StatusCheckRollup.Contexts
	s.checkNodes = append(s.checkNodes, page.Nodes...)
	s.checks = cursor{after: page.PageInfo.EndCursor, done: !page.PageInfo.HasNextPage}
}

func (s *stateRead) addReviews(p pullRequestPage) {
	if s.reviews.done {
		return
	}
	for _, v := range p.Reviews.Nodes {
		// A pending review is a draft that only its author can see.
		if v.State != "PENDING" {
			author := v.author()
			author.CanPush = v.AuthorCanPushToRepository
			s.state.Reviews = append(s.state.Reviews, Review{ID: v.FullDatabaseID, Author: author, Verdict: v.State, Inline: v.Comments.TotalCount})
		}
	}
	s.reviews = cursor{after: p.Reviews.PageInfo.EndCursor, done: !p.Reviews.PageInfo.HasNextPage}
}

func (s *stateRead) addComments(p pullRequestPage) {
	if s.comments.done {
		return
	}
	for _, v := range p.Comments.Nodes {
		s.state.Comments = append(s.state.Comments, Comment{ID: v.FullDatabaseID, Author: v.author()})
	}
	s.comments = cursor{after: p.Comments.PageInfo.EndCursor, done: !p.Comments.PageInfo.HasNextPage}
}
