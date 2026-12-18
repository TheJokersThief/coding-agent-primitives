// Package snapshot renders the current state of a pull request as one line.
package snapshot

import (
	"fmt"
	"strings"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
)

// Trusted reports if the activity of a can wake an agent. Anyone can write on a
// public pull request, so other authors are only counted.
func Trusted(a github.Author) bool {
	switch a.Association {
	case "OWNER", "MEMBER", "COLLABORATOR":
		return true
	}
	return a.Bot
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

	others := 0
	for _, c := range s.Comments {
		if !Trusted(c.Author) {
			others++
		}
	}
	for _, r := range s.Reviews {
		if !Trusted(r.Author) {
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
		pr.URL, strings.ToLower(s.State), ci, failed, verdict(s), merge, others)
}

// verdict combines the latest verdict of each trusted reviewer.
func verdict(s github.State) string {
	latest := map[string]string{}
	for _, r := range s.Reviews {
		// GitHub records the replies of the author as reviews.
		if !Trusted(r.Author) || r.Author.Login == s.PRAuthor {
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
