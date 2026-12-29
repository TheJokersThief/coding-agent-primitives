// Package cli is the perch command tree. An agent reads stdout, so results and
// errors both go there.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"slices"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/hook"
	"github.com/TheJokersThief/coding-agent-primitives/internal/safe"
	"github.com/TheJokersThief/coding-agent-primitives/internal/snapshot"
	"github.com/TheJokersThief/coding-agent-primitives/internal/update"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

const usage = `perch waits on GitHub pull requests for coding agents.

Usage:
  perch pr watch [pr...] [-R owner/repo] Print a line for each change until the watch ends.
      --stack                            Also the pull requests below and above.
      --until checks|review|merged       When the watch ends. Default: checks.
      --deadline 29m                     When one run ends.
      --all-authors                      Also report authors that are not trusted.
      --bot-comments                     Also report conversation comments of bots.
      --bots-count                       A bot review ends --until review.
      --session id                       Keep the saved state of this agent session apart. Also for reset.
  perch pr show <item> --pr N [-R owner/repo]
                                         Print the text of a review or comment.
  perch pr status [pr...] [--stack]      Print the state of pull requests.
  perch pr reset [pr...] [--stack]       Forget what the watch already reported.
  perch update [--check]                 Install the latest release, or only compare.
  perch hook pretooluse                  Judge a tool call, for the Claude Code plugin.
  perch --version

[pr] is a URL, a number or a branch. Without it, perch uses the current branch.
-R needs [pr].
`

// Exit codes.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// defaultDeadline ends a run before Monitor stops it after 30 minutes.
const defaultDeadline = 29 * time.Minute

// Env is what a command uses from its process.
type Env struct {
	Stdin   io.Reader
	Stdout  io.Writer
	Client  github.Client
	Clock   clock.Clock
	Version string
	// Events wakes a watch. It can be nil.
	Events github.Listener
	// Store keeps what a watch reported in this agent session.
	Store watch.Store
	// Updater finds newer releases. It can be nil.
	Updater       *update.Updater
	NoUpdateCheck bool
	// AutoUpdate installs a newer release when a watch finds one.
	AutoUpdate bool
	// Claude runs the claude CLI, to update the plugin.
	Claude func(ctx context.Context, args ...string) error
}

// Run executes one command and returns the exit code.
func Run(ctx context.Context, args []string, env Env) int {
	switch {
	case len(args) == 0 || isHelp(args[0]):
		return help(env.Stdout)
	case args[0] == "--version":
		_, _ = fmt.Fprintf(env.Stdout, "perch %s\n", env.Version)
		return exitOK
	case args[0] == "hook":
		if len(args) != 2 || args[1] != "pretooluse" {
			return misuse(env.Stdout, "unknown hook")
		}
		hook.PreToolUse(env.Stdin, env.Stdout)
		return exitOK
	case args[0] == "update":
		return selfUpdate(ctx, args[1:], env)
	case args[0] != "pr":
		return misuse(env.Stdout, "unknown command "+args[0])
	case len(args) == 1 || isHelp(args[1]):
		return help(env.Stdout)
	}
	switch args[1] {
	case "show":
		return show(ctx, args[2:], env)
	case "status", "watch", "reset":
		return pullRequest(ctx, args[1], args[2:], env)
	}
	return misuse(env.Stdout, "unknown command pr "+args[1])
}

func isHelp(arg string) bool { return arg == "help" || arg == "-h" || arg == "--help" }

func help(stdout io.Writer) int {
	_, _ = io.WriteString(stdout, usage)
	return exitOK
}

func pullRequest(ctx context.Context, command string, args []string, env Env) int {
	var repo, until, session string
	var deadline time.Duration
	var stack, allAuthors, botComments, botsCount bool
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&repo, "R", "", "owner/repo")
	flags.BoolVar(&stack, "stack", false, "")
	sessionFlag(flags, &session, &env.Store)
	if command == "watch" {
		flags.StringVar(&until, "until", watch.UntilChecks, "checks, review or merged")
		flags.DurationVar(&deadline, "deadline", defaultDeadline, "when the run ends")
		flags.BoolVar(&allAuthors, "all-authors", false, "")
		flags.BoolVar(&botComments, "bot-comments", false, "")
		flags.BoolVar(&botsCount, "bots-count", false, "")
	}

	positional, err := parse(flags, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return help(env.Stdout)
	case err != nil:
		return misuse(env.Stdout, err.Error())
	case slices.Contains(positional, ""):
		return misuse(env.Stdout, "a pull request argument is empty")
	case len(positional) == 0 && repo != "":
		return misuse(env.Stdout, "-R needs a pull request argument")
	case command == "watch" && until != watch.UntilChecks && until != watch.UntilReview && until != watch.UntilMerged:
		return misuse(env.Stdout, "--until is checks, review or merged")
	case command == "watch" && deadline <= 0:
		return misuse(env.Stdout, "--deadline must be more than zero")
	}

	prs, err := resolve(ctx, env.Client, positional, repo, stack)
	switch {
	case errors.Is(err, errRepositories):
		return misuse(env.Stdout, err.Error())
	case err != nil:
		return fail(env.Stdout, err)
	}

	if command == "watch" {
		notice(ctx, env)
		return watch.Run(ctx, watch.Config{
			Client: env.Client, Clock: env.Clock, Store: env.Store, Out: env.Stdout, Events: env.Events,
			Until: until, Deadline: deadline, Stack: stack,
			AllAuthors: allAuthors, BotComments: botComments, BotsCount: botsCount, Session: session,
		}, prs...)
	}
	for _, pr := range prs {
		if command == "reset" {
			if err := env.Store.Delete(pr.URL); err != nil {
				return fail(env.Stdout, err)
			}
			_, _ = fmt.Fprintf(env.Stdout, "[reset] pr=%s\n", pr.URL)
			continue
		}
		state, err := env.Client.State(ctx, pr)
		if err != nil {
			return fail(env.Stdout, err)
		}
		_, _ = fmt.Fprintln(env.Stdout, snapshot.Line(pr, state))
	}
	return exitOK
}

// sessionID permits no character that a shell reads, because the watch prints
// the ID in a command for the agent to run.
var sessionID = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// sessionFlag makes --session replace the session ID of the environment.
func sessionFlag(flags *flag.FlagSet, session *string, store *watch.Store) {
	if flags.Name() == "status" {
		return // status uses no saved state
	}
	flags.Func("session", "agent session ID", func(id string) error {
		if !sessionID.MatchString(id) {
			return errors.New("use 1 to 128 letters, digits, dots, hyphens or underscores, and start with a letter, digit or underscore")
		}
		*session, store.Session = id, id
		return nil
	})
}

var errRepositories = errors.New("the pull requests must be in one repository")

// resolve finds each pull request that the arguments name, one time.
func resolve(ctx context.Context, client github.Client, args []string, repo string, stack bool) ([]github.PR, error) {
	if len(args) == 0 {
		args = []string{""}
	}
	var prs []github.PR
	add := func(found ...github.PR) {
		for _, pr := range found {
			if !slices.ContainsFunc(prs, func(p github.PR) bool { return p.URL == pr.URL }) {
				prs = append(prs, pr)
			}
		}
	}
	for _, arg := range args {
		pr, err := client.Resolve(ctx, arg, repo)
		if err != nil {
			return nil, err
		}
		if !stack {
			add(pr)
			continue
		}
		found, err := client.Stack(ctx, pr)
		if err != nil {
			return nil, err
		}
		add(found...)
	}
	for _, pr := range prs[1:] {
		if pr.Host != prs[0].Host || pr.Owner != prs[0].Owner || pr.Repo != prs[0].Repo {
			return nil, errRepositories
		}
	}
	return prs, nil
}

// parse accepts flags before and after positional arguments, which the flag
// package does not do by itself.
func parse(flags *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := flags.Parse(args); err != nil {
			return nil, err
		}
		rest := flags.Args()
		if len(rest) == 0 {
			return positional, nil
		}
		// After "--", every argument is positional.
		if used := len(args) - len(rest); used > 0 && args[used-1] == "--" {
			return append(positional, rest...), nil
		}
		positional, args = append(positional, rest[0]), rest[1:]
	}
}

func fail(stdout io.Writer, err error) int {
	e := &github.Error{Code: github.CodeGHFailed, Message: err.Error()}
	errors.As(err, &e)
	printError(stdout, e.Code, e.Message, github.NextStep(e.Code))
	return exitError
}

func misuse(stdout io.Writer, message string) int {
	printError(stdout, "usage", message, "run: perch help")
	return exitUsage
}

const maxMessage = 300

// printError prints one error line. A message can quote text that other people
// control, so it cannot start a new line or hide characters.
func printError(stdout io.Writer, code, message, nextStep string) {
	_, _ = fmt.Fprintf(stdout, "[error] code=%s msg=\"%s\"\nNEXT: %s\n", code, safe.Line(message, maxMessage), nextStep)
}
