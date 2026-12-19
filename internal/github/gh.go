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
			PullRequest struct {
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
		}
	}
}

// maxReadRestarts stops a read of a head that does not stay the same.
const maxReadRestarts = 3

// State implements Client. It reads until the checks, reviews and comments
// have no next page.
func (g *GH) State(ctx context.Context, pr PR) (State, error) {
	var s State
	needChecks, needReviews, needComments := true, true, true
	restarts := 0
	var checks, reviews, comments string
	var nodes []checkNode
	for needChecks || needReviews || needComments {
		args := []string{"api", "graphql", "--hostname", pr.Host,
			"-f", "query=" + stateQuery,
			"-f", "owner=" + pr.Owner, "-f", "repo=" + pr.Repo,
			"-F", "number=" + strconv.Itoa(pr.Number),
			"-F", "needChecks=" + strconv.FormatBool(needChecks),
			"-F", "needReviews=" + strconv.FormatBool(needReviews),
			"-F", "needComments=" + strconv.FormatBool(needComments),
		}
		for name, cursor := range map[string]string{"checks": checks, "reviews": reviews, "comments": comments} {
			if cursor != "" {
				args = append(args, "-f", name+"="+cursor)
			}
		}
		out, err := g.Run(ctx, args...)
		if err != nil {
			return State{}, err
		}
		var r response
		if err := json.Unmarshal(out, &r); err != nil {
			return State{}, unreadable(err)
		}
		p := r.Data.Repository.PullRequest
		// A push between two pages makes the earlier pages, and the cursors,
		// belong to the old commit. So start the whole read again.
		if s.Head != "" && p.HeadRefOid != s.Head {
			if restarts++; restarts > maxReadRestarts {
				return State{}, &Error{Code: CodeGHFailed, Message: "the head commit changed during each read"}
			}
			s, nodes = State{}, nil
			needChecks, needReviews, needComments = true, true, true
			checks, reviews, comments = "", "", ""
			continue
		}
		s.State, s.Mergeable = p.State, p.Mergeable
		s.Draft, s.Head, s.Viewer = p.IsDraft, p.HeadRefOid, r.Data.Viewer.Login
		if p.Author != nil {
			s.PRAuthor = p.Author.Login
		}
		if needChecks {
			needChecks = false
			if n := p.Commits.Nodes; len(n) > 0 && n[0].Commit.StatusCheckRollup != nil {
				page := n[0].Commit.StatusCheckRollup.Contexts
				nodes = append(nodes, page.Nodes...)
				needChecks, checks = page.PageInfo.HasNextPage, page.PageInfo.EndCursor
			}
		}
		if needReviews {
			for _, v := range p.Reviews.Nodes {
				// A pending review is a draft that only its author can see.
				if v.State != "PENDING" {
					author := v.author()
					author.CanPush = v.AuthorCanPushToRepository
					s.Reviews = append(s.Reviews, Review{ID: v.FullDatabaseID, Author: author, Verdict: v.State, Inline: v.Comments.TotalCount})
				}
			}
			needReviews, reviews = p.Reviews.PageInfo.HasNextPage, p.Reviews.PageInfo.EndCursor
		}
		if needComments {
			for _, v := range p.Comments.Nodes {
				s.Comments = append(s.Comments, Comment{ID: v.FullDatabaseID, Author: v.author()})
			}
			needComments, comments = p.Comments.PageInfo.HasNextPage, p.Comments.PageInfo.EndCursor
		}
	}
	s.Checks = newest(nodes)
	return s, nil
}
