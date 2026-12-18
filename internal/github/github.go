// Package github reads pull requests. Callers depend on Client, so that tests
// can use Fake and need no network.
package github

import "context"

// PR identifies one pull request.
type PR struct {
	URL, Host, Owner, Repo string
	Number                 int
}

// Author is the writer of a review or comment.
type Author struct {
	Login, Association string
	Bot                bool
	// CanPush is known for the author of a review only.
	CanPush bool
}

// Check is one check run or commit status on the head commit.
type Check struct {
	ID, Name, URL string
	Done, Failed  bool
	Skipped       bool // skipped or neutral
	Status        bool // a commit status, which sends no event
}

// Review is one submitted review. Verdict is the GraphQL review state.
type Review struct {
	ID      string
	Author  Author
	Verdict string
	Inline  int // inline comments
}

// Comment is one conversation comment.
type Comment struct {
	ID     string
	Author Author
}

// State is what GitHub reports about a pull request at one time.
type State struct {
	State     string // OPEN, CLOSED or MERGED
	Mergeable string // MERGEABLE, CONFLICTING or UNKNOWN
	PRAuthor  string
	Viewer    string // the login that gh uses
	Head      string // the head commit
	Draft     bool
	Checks    []Check
	Reviews   []Review // oldest first
	Comments  []Comment
}

// Inline is one comment on a line of a review.
type Inline struct {
	Path string
	Line int
	Body string
}

// Item is the text of one review or conversation comment.
type Item struct {
	Author             Author
	Verdict, URL, Body string
	Inline             []Inline
}

// Client reads pull requests.
type Client interface {
	// Resolve finds a pull request from a URL, number, branch or, if arg is
	// empty, the current branch.
	Resolve(ctx context.Context, arg, repo string) (PR, error)
	State(ctx context.Context, pr PR) (State, error)
	// Stack returns the open pull requests linked to pr by base and head
	// branches, with pr, from the bottom up.
	Stack(ctx context.Context, pr PR) ([]PR, error)
	// Item reads one "review" or "comment" of pr.
	Item(ctx context.Context, pr PR, kind, id string) (Item, error)
}

// Error codes.
const (
	CodeAuth      = "auth"
	CodeNotFound  = "not_found"
	CodeGHMissing = "gh_missing"
	CodeGHFailed  = "gh_failed"
)

// Error is a failure that the user or agent can act on.
type Error struct {
	Code, Message string
}

func (e *Error) Error() string { return e.Code + ": " + e.Message }
