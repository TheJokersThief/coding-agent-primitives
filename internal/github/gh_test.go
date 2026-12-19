package github

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"testing"
)

var pull = PR{URL: "https://github.com/o/r/pull/12", Host: "github.com", Owner: "o", Repo: "r", Number: 12}

// replay answers each call with the next fixture and records the arguments.
func replay(t *testing.T, calls *[][]string, fixtures ...string) *GH {
	t.Helper()
	return &GH{Run: func(_ context.Context, args ...string) ([]byte, error) {
		*calls = append(*calls, args)
		if len(*calls) > len(fixtures) {
			t.Fatalf("unexpected call %v", args)
		}
		return os.ReadFile("testdata/" + fixtures[len(*calls)-1])
	}}
}

func TestStateReadsACapturedPullRequest(t *testing.T) {
	var calls [][]string
	s, err := replay(t, &calls, "state.json").State(context.Background(), pull)
	if err != nil {
		t.Fatal(err)
	}
	if s.State != "MERGED" || s.Mergeable != "UNKNOWN" || s.PRAuthor != "user1" {
		t.Errorf("got %s %s %s", s.State, s.Mergeable, s.PRAuthor)
	}
	if len(s.Checks) != 11 || len(s.Reviews) != 4 || len(s.Comments) != 1 {
		t.Fatalf("got %d checks, %d reviews, %d comments", len(s.Checks), len(s.Reviews), len(s.Comments))
	}
	if want := (Author{Login: "user2", Association: "CONTRIBUTOR", Bot: true}); s.Reviews[0].Author != want {
		t.Errorf("got %+v", s.Reviews[0].Author)
	}
}

func TestStateReadsEveryPage(t *testing.T) {
	var calls [][]string
	s, err := replay(t, &calls, "state_page1.json", "state_page2.json").State(context.Background(), pull)
	if err != nil {
		t.Fatal(err)
	}
	done, failed := 0, 0
	for _, c := range s.Checks {
		if c.Done {
			done++
		}
		if c.Failed {
			failed++
		}
	}
	if len(s.Checks) != 5 || done != 3 || failed != 1 || len(s.Reviews) != 4 {
		t.Errorf("got %d checks, %d done, %d failed, %d reviews", len(s.Checks), done, failed, len(s.Reviews))
	}
	for _, arg := range []string{"checks=cursor1", "needChecks=true", "needReviews=false"} {
		if !slices.Contains(calls[1], arg) {
			t.Errorf("second call has no %s: %v", arg, calls[1])
		}
	}
}

func TestResolve(t *testing.T) {
	var got []string
	g := &GH{Run: func(_ context.Context, args ...string) ([]byte, error) {
		got = args
		return []byte(`{"number":12,"url":"https://ghe.example.com/o/r/pull/12"}`), nil
	}}
	pr, err := g.Resolve(context.Background(), "my-branch", "o/r")
	if err != nil {
		t.Fatal(err)
	}
	if want := (PR{URL: "https://ghe.example.com/o/r/pull/12", Host: "ghe.example.com", Owner: "o", Repo: "r", Number: 12}); pr != want {
		t.Errorf("got %+v", pr)
	}
	if want := []string{"pr", "view", "--json", "number,url", "-R", "o/r", "--", "my-branch"}; !slices.Equal(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestFailuresHaveACode(t *testing.T) {
	cases := []struct {
		name, stderr string
		exit         int
		want         string
	}{
		{"not logged in", "To get started with GitHub CLI, please run:  gh auth login", 4, CodeAuth},
		{"bad token", "HTTP 401: Bad credentials", 1, CodeAuth},
		{"no such pull request", "GraphQL: Could not resolve to a PullRequest with the number of 999999. (repository.pullRequest)", 1, CodeNotFound},
		{"branch without pull request", `no pull requests found for branch "x"`, 1, CodeNotFound},
		{"other", "something broke", 1, CodeGHFailed},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var e *Error
			if err := classify(c.exit, c.stderr); !errors.As(err, &e) || e.Code != c.want {
				t.Errorf("got %v, want %s", err, c.want)
			}
		})
	}
}

func TestMissingGH(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, err := New().Resolve(context.Background(), "1", "")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeGHMissing || errors.Is(err, exec.ErrNotFound) {
		t.Errorf("got %v", err)
	}
}

func page(oid string, next bool, nodes string) []byte {
	return []byte(`{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"` + oid + `","commits":{"nodes":[{"commit":{"oid":"` + oid +
		`","statusCheckRollup":{"contexts":{"pageInfo":{"hasNextPage":` + strconv.FormatBool(next) +
		`,"endCursor":"c"},"nodes":[` + nodes + `]}}}}]}}}}}`)
}

func pages(responses ...[]byte) *GH {
	i := 0
	return &GH{Run: func(context.Context, ...string) ([]byte, error) {
		i++
		return responses[i-1], nil
	}}
}

func checkRun(name, workflow, startedAt, conclusion string) string {
	return `{"__typename":"CheckRun","name":"` + name + `","status":"COMPLETED","conclusion":"` + conclusion +
		`","startedAt":"` + startedAt + `","checkSuite":{"workflowRun":{"event":"pull_request","workflow":{"name":"` + workflow + `"}}}}`
}

func TestStateKeepsOnlyTheNewestRunOfACheck(t *testing.T) {
	nodes := checkRun("test", "CI", "2026-01-01T10:05:00Z", "SUCCESS") + "," +
		checkRun("test", "CI", "2026-01-01T10:00:00Z", "CANCELLED") + "," +
		checkRun("test", "Nightly", "2026-01-01T09:00:00Z", "STALE")
	s, err := pages(page("a", false, nodes)).State(context.Background(), pull)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Checks) != 2 || s.Checks[0].Failed || !s.Checks[1].Failed || s.Checks[0].ID == s.Checks[1].ID {
		t.Errorf("got %+v", s.Checks)
	}
}

func TestStateRestartsTheChecksAfterAPush(t *testing.T) {
	s, err := pages(
		page("a", true, checkRun("old", "CI", "", "FAILURE")),
		page("b", false, checkRun("new-second-page", "CI", "", "SUCCESS")),
		page("b", false, checkRun("new", "CI", "", "SUCCESS")),
	).State(context.Background(), pull)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Checks) != 1 || s.Checks[0].Name != "new" {
		t.Errorf("got %+v", s.Checks)
	}
}

// A push can also arrive while only the reviews have another page. The checks
// that were already read then belong to the old commit.
func TestStateStartsAgainAfterAPushBetweenReviewPages(t *testing.T) {
	first := strings.Replace(string(page("a", false, checkRun("old", "CI", "", "FAILURE"))),
		`"commits"`, `"reviews":{"pageInfo":{"hasNextPage":true,"endCursor":"r"},"nodes":[]},"commits"`, 1)
	s, err := pages(
		[]byte(first),
		page("b", false, checkRun("ignored", "CI", "", "SUCCESS")),
		page("b", false, checkRun("new", "CI", "", "SUCCESS")),
	).State(context.Background(), pull)
	if err != nil {
		t.Fatal(err)
	}
	if s.Head != "b" || len(s.Checks) != 1 || s.Checks[0].Name != "new" {
		t.Errorf("got head %q checks %+v", s.Head, s.Checks)
	}
}

func TestStateDropsOldChecksWhenTheNewCommitHasNone(t *testing.T) {
	none := []byte(`{"data":{"repository":{"pullRequest":{"state":"OPEN","headRefOid":"b"}}}}`)
	s, err := pages(page("a", true, checkRun("old", "CI", "", "FAILURE")), none, none).State(context.Background(), pull)
	if err != nil {
		t.Fatal(err)
	}
	if s.Head != "b" || len(s.Checks) != 0 {
		t.Errorf("got head %q checks %+v", s.Head, s.Checks)
	}
}

func TestStateGivesUpOnAHeadThatKeepsChanging(t *testing.T) {
	var responses [][]byte
	for i := range 20 {
		responses = append(responses, page(strconv.Itoa(i), true, ""))
	}
	_, err := pages(responses...).State(context.Background(), pull)
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeGHFailed {
		t.Errorf("got %v", err)
	}
}

func TestInterruptedCallSaysSo(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New().Resolve(ctx, "1", "")
	var e *Error
	if !errors.As(err, &e) || e.Message != "gh was interrupted: context canceled" {
		t.Errorf("got %v", err)
	}
}
