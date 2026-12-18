package github

import (
	"context"
	"slices"
	"testing"
)

func TestStackFollowsBaseAndHeadBranches(t *testing.T) {
	g := answers(t, map[string]string{
		"defaultBranchRef": `{"defaultBranchRef":{"name":"main"}}`,
		"number,url,baseRefName,headRefName,isCrossRepository": `[
			{"number":1,"url":"u1","baseRefName":"main","headRefName":"a"},
			{"number":2,"url":"u2","baseRefName":"a","headRefName":"b"},
			{"number":3,"url":"u3","baseRefName":"b","headRefName":"c"},
			{"number":4,"url":"u4","baseRefName":"main","headRefName":"other"},
			{"number":5,"url":"u5","baseRefName":"release","headRefName":"main"},
			{"number":6,"url":"u6","baseRefName":"a","headRefName":"b","isCrossRepository":true}]`,
	})
	prs, err := g.Stack(context.Background(), PR{Host: "github.com", Owner: "o", Repo: "r", Number: 2})
	if err != nil {
		t.Fatal(err)
	}
	var numbers []int
	for _, p := range prs {
		numbers = append(numbers, p.Number)
	}
	// The default branch links nothing, and neither does the branch of a fork.
	if !slices.Equal(numbers, []int{1, 2, 3}) || prs[0].Owner != "o" || prs[0].URL != "u1" {
		t.Errorf("got %v", numbers)
	}
}
