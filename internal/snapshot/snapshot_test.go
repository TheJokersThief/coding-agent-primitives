package snapshot_test

import (
	"testing"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/snapshot"
)

var (
	sam     = github.Author{Login: "sam", Association: "MEMBER"}
	kit     = github.Author{Login: "kit", Association: "COLLABORATOR"}
	bot     = github.Author{Login: "reviewbot", Association: "NONE", Bot: true}
	passer  = github.Author{Login: "passer", Association: "CONTRIBUTOR"}
	hidden  = github.Author{Login: "tidy", Association: "CONTRIBUTOR", CanPush: true}
	prOwner = github.Author{Login: "ada", Association: "OWNER"}
)

func TestLine(t *testing.T) {
	const url = "https://github.com/o/r/pull/12"
	cases := []struct {
		name  string
		state github.State
		want  string
	}{
		{
			name:  "new pull request",
			state: github.State{State: "OPEN", Mergeable: "UNKNOWN"},
			want:  "[snapshot] pr=" + url + " state=open ci=none failed=0 review=none merge=unknown others=0",
		},
		{
			name: "checks in progress and failed",
			state: github.State{State: "OPEN", Mergeable: "MERGEABLE", Checks: []github.Check{
				{Name: "lint", Done: true, Failed: true}, {Name: "test", Done: true}, {Name: "build"},
			}},
			want: "[snapshot] pr=" + url + " state=open ci=2/3 failed=1 review=none merge=clean others=0",
		},
		{
			name: "changes requested wins over an approval and a later comment",
			state: github.State{State: "OPEN", Mergeable: "CONFLICTING", Reviews: []github.Review{
				{Author: sam, Verdict: "CHANGES_REQUESTED"},
				{Author: kit, Verdict: "APPROVED"},
				{Author: sam, Verdict: "COMMENTED"},
			}},
			want: "[snapshot] pr=" + url + " state=open ci=none failed=0 review=changes_requested merge=conflict others=0",
		},
		{
			name: "a dismissed review does not count",
			state: github.State{State: "MERGED", Mergeable: "UNKNOWN", Reviews: []github.Review{
				{Author: sam, Verdict: "CHANGES_REQUESTED"},
				{Author: sam, Verdict: "DISMISSED"},
				{Author: kit, Verdict: "APPROVED"},
			}},
			want: "[snapshot] pr=" + url + " state=merged ci=none failed=0 review=approved merge=unknown others=0",
		},
		{
			name: "untrusted authors are only a count and bots are trusted",
			state: github.State{State: "OPEN", Mergeable: "MERGEABLE",
				Reviews:  []github.Review{{Author: passer, Verdict: "APPROVED"}, {Author: bot, Verdict: "COMMENTED"}},
				Comments: []github.Comment{{Author: passer}, {Author: sam}},
			},
			want: "[snapshot] pr=" + url + " state=open ci=none failed=0 review=commented merge=clean others=2",
		},
		{
			name: "replies by the author of the pull request are not a review",
			state: github.State{State: "OPEN", Mergeable: "MERGEABLE", PRAuthor: "ada",
				Reviews: []github.Review{{Author: prOwner, Verdict: "COMMENTED"}},
			},
			want: "[snapshot] pr=" + url + " state=open ci=none failed=0 review=none merge=clean others=0",
		},
		{
			name: "push access makes a reviewer and their comments trusted",
			state: github.State{State: "OPEN", Mergeable: "MERGEABLE",
				Reviews:  []github.Review{{Author: hidden, Verdict: "APPROVED"}},
				Comments: []github.Comment{{Author: github.Author{Login: "tidy", Association: "CONTRIBUTOR"}}},
			},
			want: "[snapshot] pr=" + url + " state=open ci=none failed=0 review=approved merge=clean others=0",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := snapshot.Line(github.PR{URL: url}, c.state); got != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
}
