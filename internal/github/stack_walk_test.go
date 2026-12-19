package github

import (
	"slices"
	"testing"
)

func numbers(prs []branchPR) []int {
	var n []int
	for _, p := range prs {
		n = append(n, p.Number)
	}
	return n
}

func TestStackWalks(t *testing.T) {
	branch := func(n int, base, head string) branchPR {
		return branchPR{Number: n, BaseRefName: base, HeadRefName: head}
	}
	fork := branch(9, "main", "one")
	fork.IsCrossRepository = true
	// 1 <- 2 <- 3, and 4 and 5 both on 3. 6 and 7 form a cycle.
	open := []branchPR{
		fork, branch(3, "two", "three"), branch(1, "main", "one"), branch(5, "three", "five"),
		branch(2, "one", "two"), branch(4, "three", "four"), branch(6, "b", "a"), branch(7, "a", "b"),
	}
	for _, c := range []struct {
		start        branchPR
		below, above []int
	}{
		{branch(3, "two", "three"), []int{1, 2}, []int{5, 4}},
		{branch(1, "main", "one"), nil, []int{2, 3, 5, 4}},
		{branch(6, "b", "a"), []int{7}, nil},
	} {
		seen := map[int]bool{c.start.Number: true}
		down, up := below(open, c.start, "main", seen), above(open, c.start, "main", seen)
		if !slices.Equal(numbers(down), c.below) || !slices.Equal(numbers(up), c.above) {
			t.Errorf("from %d: below %v above %v", c.start.Number, numbers(down), numbers(up))
		}
	}
}
