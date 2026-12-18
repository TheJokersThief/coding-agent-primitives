package watch_test

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

var pull = github.PR{URL: url, Host: "github.com", Owner: "o", Repo: "r", Number: 12}

func author(login, association string, bot bool) github.Author {
	return github.Author{Login: login, Association: association, Bot: bot}
}

// talk watches a pull request that gets the reviews and comments of after.
func talk(t *testing.T, cfg watch.Config, after github.State) string {
	t.Helper()
	clock := &autoClock{now: start}
	var out strings.Builder
	cfg.Client = world{clock, func(e time.Duration) (github.State, error) {
		if e == 0 {
			return open(check("test", "")), nil
		}
		return after, nil
	}}
	cfg.Clock, cfg.Out, cfg.Store, cfg.Deadline = clock, &out, watch.Store{Dir: t.TempDir()}, 90*time.Second
	watch.Run(context.Background(), cfg, pull)
	return out.String()
}

func conversation() github.State {
	s := open(check("test", ""))
	sam, passer := author("sam", "MEMBER", false), author("passer", "NONE", false)
	robot, me := author("robot", "NONE", true), author("ada", "OWNER", false)
	s.Reviews = []github.Review{
		{ID: "881", Author: sam, Verdict: "CHANGES_REQUESTED", Inline: 3},
		{ID: "882", Author: passer, Verdict: "APPROVED"},
		{ID: "883", Author: robot, Verdict: "COMMENTED", Inline: 1},
	}
	s.Comments = []github.Comment{{ID: "5", Author: me}, {ID: "6", Author: robot}, {ID: "7", Author: passer}}
	return s
}

func changes(out string) []string {
	var got []string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "[review]") || strings.HasPrefix(line, "[comment]") {
			got = append(got, line)
		}
	}
	return got
}

func TestOnlyTrustedAuthorsAndBotReviewsWake(t *testing.T) {
	out := talk(t, watch.Config{Until: "merged"}, conversation())
	expect(t, changes(out),
		`[review] pr=12 by=sam assoc=MEMBER verdict=changes_requested inline=3 show="perch pr show review/881 -R o/r --pr 12"`,
		`[review] pr=12 by=robot assoc=NONE bot=true verdict=commented inline=1 show="perch pr show review/883 -R o/r --pr 12"`,
		`[comment] pr=12 by=ada assoc=OWNER you=true show="perch pr show comment/5 -R o/r --pr 12"`)
}

func TestFlagsIncludeOtherAuthorsAndBotComments(t *testing.T) {
	out := talk(t, watch.Config{Until: "merged", AllAuthors: true, BotComments: true}, conversation())
	if got := changes(out); len(got) != 6 {
		t.Errorf("got %v", got)
	}
}

func TestAReviewEndsTheWaitWithTheCommandToReadIt(t *testing.T) {
	out := talk(t, watch.Config{Until: "review"}, conversation())
	want := "[end] pr=12 reason=reviewed\nNEXT: read the review: perch pr show review/881 -R o/r --pr 12\n"
	if !strings.HasSuffix(out, want) {
		t.Errorf("got:\n%s", out)
	}
}

func TestABotReviewEndsTheWaitOnlyWithTheFlag(t *testing.T) {
	s := open(check("test", ""))
	s.Reviews = []github.Review{{ID: "9", Author: author("robot", "NONE", true), Verdict: "COMMENTED"}}
	if out := talk(t, watch.Config{Until: "review"}, s); strings.Contains(out, "reason=reviewed") {
		t.Errorf("got:\n%s", out)
	}
	out := talk(t, watch.Config{Until: "review", BotsCount: true}, s)
	if !strings.Contains(out, "reason=reviewed") || !strings.Contains(out, "--until review --bots-count") && !strings.Contains(out, "perch pr show review/9") {
		t.Errorf("got:\n%s", out)
	}
}

func TestALongBacklogComesInParts(t *testing.T) {
	s := open(check("test", ""))
	for i := range 14 {
		s.Comments = append(s.Comments, github.Comment{ID: fmt.Sprint(i), Author: author("sam", "MEMBER", false)})
	}
	out := talk(t, watch.Config{Until: "merged"}, s)
	first, rest, found := strings.Cut(out, "[more] pr=12 count=4\n")
	if !found || len(changes(first)) != 10 || len(changes(rest)) != 4 {
		t.Errorf("got:\n%s", out)
	}
}
