// Package snapshot renders the current state of a pull request as one line.
package snapshot

import (
	"fmt"
	"strings"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
)

// Trust returns a test for the authors whose activity on s can wake an agent.
// Anyone can write on a public pull request, so other authors are only counted.
func Trust(s github.State) func(github.Author) bool {
	// GitHub reports a member with a hidden membership as CONTRIBUTOR, so
	// push access on a review also counts, for that author's comments too.
	pushers := map[string]bool{}
	for _, r := range s.Reviews {
		if r.Author.CanPush {
			pushers[r.Author.Login] = true
		}
	}
	return func(a github.Author) bool {
		switch a.Association {
		case "OWNER", "MEMBER", "COLLABORATOR":
			return true
		}
		return a.Bot || pushers[a.Login]
	}
}

// Line renders the snapshot line. It contains no text that other people wrote.
func Line(pr github.PR, s github.State) string {
	ci := "none"
	done, failed := 0, 0
	for _, c := range s.Checks {
		if c.Done {
			done++
		}
		if c.Failed {
			failed++
		}
	}
	if len(s.Checks) > 0 {
		ci = fmt.Sprintf("%d/%d", done, len(s.Checks))
	}

	trusted := Trust(s)
	others := 0
	for _, c := range s.Comments {
		if !trusted(c.Author) {
			others++
		}
	}
	for _, r := range s.Reviews {
		if !trusted(r.Author) {
			others++
		}
	}

	merge := "unknown"
	switch s.Mergeable {
	case "MERGEABLE":
		merge = "clean"
	case "CONFLICTING":
		merge = "conflict"
	}

	return fmt.Sprintf("[snapshot] pr=%s state=%s ci=%s failed=%d review=%s merge=%s others=%d",
		pr.URL, strings.ToLower(s.State), ci, failed, verdict(s, trusted), merge, others)
}

// verdict combines the latest verdict of each trusted reviewer.
func verdict(s github.State, trusted func(github.Author) bool) string {
	latest := map[string]string{}
	for _, r := range s.Reviews {
		// GitHub records the replies of the author as reviews.
		if !trusted(r.Author) || r.Author.Login == s.PRAuthor {
			continue
		}
		switch r.Verdict {
		case "APPROVED", "CHANGES_REQUESTED":
			latest[r.Author.Login] = r.Verdict
		case "DISMISSED":
			delete(latest, r.Author.Login)
		case "COMMENTED":
			if latest[r.Author.Login] == "" {
				latest[r.Author.Login] = r.Verdict
			}
		}
	}
	for _, v := range []string{"CHANGES_REQUESTED", "APPROVED", "COMMENTED"} {
		for _, got := range latest {
			if got == v {
				return strings.ToLower(v)
			}
		}
	}
	return "none"
}
