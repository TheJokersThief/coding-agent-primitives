package github

import (
	"context"
	"encoding/json"
	"slices"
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

	i := slices.IndexFunc(open, func(p branchPR) bool { return p.Number == pr.Number })
	if i < 0 {
		return []PR{pr}, nil
	}
	start, trunk := open[i], view.DefaultBranchRef.Name
	seen := map[int]bool{start.Number: true}
	stack := append(below(open, start, trunk, seen), start)
	stack = append(stack, above(open, start, trunk, seen)...)

	prs := make([]PR, len(stack))
	for i, p := range stack {
		prs[i] = PR{URL: p.URL, Host: pr.Host, Owner: pr.Owner, Repo: pr.Repo, Number: p.Number}
	}
	return prs, nil
}

// below returns the chain under start, from the bottom up. Each one is the
// pull request whose head is the base of the one above it.
func below(open []branchPR, start branchPR, trunk string, seen map[int]bool) []branchPR {
	var chain []branchPR
	for low := start; low.BaseRefName != trunk; {
		i := slices.IndexFunc(open, func(p branchPR) bool {
			return !seen[p.Number] && !p.IsCrossRepository && p.HeadRefName == low.BaseRefName
		})
		if i < 0 {
			break
		}
		low = open[i]
		seen[low.Number] = true
		chain = append(chain, low)
	}
	slices.Reverse(chain)
	return chain
}

// above returns the pull requests over start: each one whose base is the head
// of start or of one already found.
func above(open []branchPR, start branchPR, trunk string, seen map[int]bool) []branchPR {
	found := []branchPR{start}
	for i := 0; i < len(found); i++ {
		base := found[i]
		if base.IsCrossRepository || base.HeadRefName == trunk {
			continue
		}
		for _, p := range open {
			if !seen[p.Number] && p.BaseRefName == base.HeadRefName {
				seen[p.Number] = true
				found = append(found, p)
			}
		}
	}
	return found[1:]
}
