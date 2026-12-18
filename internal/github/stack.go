package github

import (
	"context"
	"encoding/json"
)

type branchPR struct {
	Number                   int
	URL                      string
	BaseRefName, HeadRefName string
	// A branch of a fork has the same name as a branch of the repository
	// without being that branch.
	IsCrossRepository bool
}

// Stack returns the open pull requests below and above pr, and pr itself, from
// the bottom up.
func (g *GH) Stack(ctx context.Context, pr PR) ([]PR, error) {
	repo := pr.Host + "/" + pr.Owner + "/" + pr.Repo
	read := func(into any, args ...string) error {
		out, err := g.Run(ctx, args...)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(out, into); err != nil {
			return unreadable(err)
		}
		return nil
	}
	var view struct{ DefaultBranchRef struct{ Name string } }
	if err := read(&view, "repo", "view", repo, "--json", "defaultBranchRef"); err != nil {
		return nil, err
	}
	var open []branchPR
	if err := read(&open, "pr", "list", "-R", repo, "--state", "open", "--limit", "500",
		"--json", "number,url,baseRefName,headRefName,isCrossRepository"); err != nil {
		return nil, err
	}

	var start *branchPR
	for i := range open {
		if open[i].Number == pr.Number {
			start = &open[i]
		}
	}
	if start == nil {
		return []PR{pr}, nil
	}
	trunk := view.DefaultBranchRef.Name
	seen := map[int]bool{start.Number: true}
	stack := []branchPR{*start}
	// Below: the pull request whose head is the base of the lowest one.
	for again := true; again; {
		again = false
		for _, p := range open {
			low := stack[0]
			if !seen[p.Number] && !p.IsCrossRepository && low.BaseRefName != trunk && p.HeadRefName == low.BaseRefName {
				seen[p.Number], again = true, true
				stack = append([]branchPR{p}, stack...)
				break
			}
		}
	}
	// Above: each pull request whose base is the head of one from start up.
	above := []branchPR{*start}
	for i := 0; i < len(above); i++ {
		for _, p := range open {
			if !seen[p.Number] && !above[i].IsCrossRepository && above[i].HeadRefName != trunk && p.BaseRefName == above[i].HeadRefName {
				seen[p.Number] = true
				above = append(above, p)
				stack = append(stack, p)
			}
		}
	}

	prs := make([]PR, len(stack))
	for i, p := range stack {
		prs[i] = PR{URL: p.URL, Host: pr.Host, Owner: pr.Owner, Repo: pr.Repo, Number: p.Number}
	}
	return prs, nil
}
