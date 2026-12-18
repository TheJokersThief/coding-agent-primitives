package github

import "context"

// Fake is an in-memory Client. PRs maps the argument of Resolve to a pull
// request and States maps a pull request URL to its state.
type Fake struct {
	PRs    map[string]PR
	States map[string]State
	Items  map[string]Item // by "kind/id"
	Stacks map[string][]PR // by pull request URL
}

// Resolve implements Client.
func (f *Fake) Resolve(_ context.Context, arg, _ string) (PR, error) {
	pr, ok := f.PRs[arg]
	if !ok {
		return PR{}, &Error{Code: CodeNotFound, Message: "no pull request " + arg}
	}
	return pr, nil
}

// State implements Client.
func (f *Fake) State(_ context.Context, pr PR) (State, error) {
	s, ok := f.States[pr.URL]
	if !ok {
		return State{}, &Error{Code: CodeNotFound, Message: "no state for " + pr.URL}
	}
	return s, nil
}

// Item implements Client.
func (f *Fake) Item(_ context.Context, _ PR, kind, id string) (Item, error) {
	item, ok := f.Items[kind+"/"+id]
	if !ok {
		return Item{}, &Error{Code: CodeNotFound, Message: "no " + kind + " " + id}
	}
	return item, nil
}

// Stack implements Client.
func (f *Fake) Stack(_ context.Context, pr PR) ([]PR, error) {
	if stack, ok := f.Stacks[pr.URL]; ok {
		return stack, nil
	}
	return []PR{pr}, nil
}
