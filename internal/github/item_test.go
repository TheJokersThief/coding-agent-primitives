package github

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

func answers(t *testing.T, byPath map[string]string) *GH {
	t.Helper()
	return &GH{Run: func(_ context.Context, args ...string) ([]byte, error) {
		for path, body := range byPath {
			if slices.Contains(args, path) {
				return []byte(body), nil
			}
		}
		return nil, &Error{Code: CodeNotFound, Message: "HTTP 404"}
	}}
}

func TestItemReadsAReviewWithItsInlineComments(t *testing.T) {
	g := answers(t, map[string]string{
		"repos/o/r/pulls/12/reviews/881":          `{"user":{"login":"sam"},"author_association":"MEMBER","state":"CHANGES_REQUESTED","body":"Please fix.","html_url":"https://x/1"}`,
		"repos/o/r/pulls/12/reviews/881/comments": `[[{"path":"main.go","line":42,"body":"panics"}],[{"path":"a.go","original_line":7,"body":"old"}]]`,
	})
	item, err := g.Item(context.Background(), pull, "review", "881")
	if err != nil {
		t.Fatal(err)
	}
	want := []Inline{{Path: "main.go", Line: 42, Body: "panics"}, {Path: "a.go", Line: 7, Body: "old"}}
	if item.Author.Login != "sam" || item.Verdict != "CHANGES_REQUESTED" || item.Body != "Please fix." || !slices.Equal(item.Inline, want) {
		t.Errorf("got %+v", item)
	}
}

func TestItemRefusesACommentOfAnotherPullRequest(t *testing.T) {
	g := answers(t, map[string]string{
		"repos/o/r/issues/comments/5": `{"user":{"login":"sam"},"body":"hi","issue_url":"https://api.github.com/repos/o/r/issues/112"}`,
	})
	_, err := g.Item(context.Background(), pull, "comment", "5")
	var e *Error
	if !errors.As(err, &e) || e.Code != CodeNotFound || !strings.Contains(e.Message, "12") {
		t.Errorf("got %v", err)
	}
}
