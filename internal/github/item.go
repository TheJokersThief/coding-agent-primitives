package github

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

type restItem struct {
	User              *struct{ Login, Type string }
	AuthorAssociation string `json:"author_association"`
	State, Body       string
	HTMLURL           string `json:"html_url"`
	IssueURL          string `json:"issue_url"`
}

// Item implements Client with the REST API. kind is "review" or "comment".
func (g *GH) Item(ctx context.Context, pr PR, kind, id string) (Item, error) {
	get := func(into any, path string, flags ...string) error {
		args := append([]string{"api", "--hostname", pr.Host}, flags...)
		out, err := g.Run(ctx, append(args, path)...)
		if err != nil {
			return err
		}
		if err := json.Unmarshal(out, into); err != nil {
			return unreadable(err)
		}
		return nil
	}

	repo := "repos/" + pr.Owner + "/" + pr.Repo
	path := repo + "/issues/comments/" + id
	if kind == "review" {
		path = repo + "/pulls/" + strconv.Itoa(pr.Number) + "/reviews/" + id
	}
	var r restItem
	if err := get(&r, path); err != nil {
		return Item{}, err
	}
	// The comment path does not name the pull request, so check it here.
	if kind == "comment" && !strings.HasSuffix(r.IssueURL, "/issues/"+strconv.Itoa(pr.Number)) {
		return Item{}, &Error{Code: CodeNotFound, Message: "comment " + id + " is not on pull request " + strconv.Itoa(pr.Number)}
	}

	item := Item{Author: Author{Association: r.AuthorAssociation}, Verdict: r.State, URL: r.HTMLURL, Body: r.Body}
	if r.User != nil {
		item.Author.Login, item.Author.Bot = r.User.Login, r.User.Type == "Bot"
	}
	if kind != "review" {
		return item, nil
	}
	// --slurp gives one array for each page.
	var pages [][]struct {
		Path, Body   string
		Line         int
		OriginalLine int `json:"original_line"`
	}
	if err := get(&pages, path+"/comments", "--paginate", "--slurp"); err != nil {
		return Item{}, err
	}
	for _, page := range pages {
		for _, c := range page {
			line := c.Line
			if line == 0 {
				line = c.OriginalLine // the diff changed after the comment
			}
			item.Inline = append(item.Inline, Inline{Path: c.Path, Line: line, Body: c.Body})
		}
	}
	return item, nil
}
