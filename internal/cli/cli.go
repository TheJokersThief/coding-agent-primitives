// Package cli is the perch command tree. An agent reads stdout, so results and
// errors both go there.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/safe"
	"github.com/TheJokersThief/coding-agent-primitives/internal/snapshot"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

const usage = `perch waits on GitHub pull requests for coding agents.

Usage:
  perch pr watch [pr] [-R owner/repo]    Print a line for each change until the watch ends.
      --until checks|review|merged       When the watch ends. Default: checks.
      --deadline 29m                     When one run ends.
      --all-authors                      Also report authors that are not trusted.
      --bot-comments                     Also report conversation comments of bots.
      --bots-count                       A bot review ends --until review.
  perch pr show <item> --pr N [-R owner/repo]
                                         Print the text of a review or comment.
  perch pr status [pr] [-R owner/repo]   Print the state of a pull request.
  perch pr reset [pr] [-R owner/repo]    Forget what the watch already reported.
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
	Stdout  io.Writer
	Client  github.Client
	Clock   clock.Clock
	Version string
	// Events wakes a watch. It can be nil.
	Events github.Listener
	// Store keeps what a watch reported in this agent session.
	Store watch.Store
}

// Run executes one command and returns the exit code.
func Run(ctx context.Context, args []string, env Env) int {
	switch {
	case len(args) == 0 || isHelp(args[0]):
		return help(env.Stdout)
	case args[0] == "--version":
		_, _ = fmt.Fprintf(env.Stdout, "perch %s\n", env.Version)
		return exitOK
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
	var repo, until string
	var deadline time.Duration
	var allAuthors, botComments, botsCount bool
	flags := flag.NewFlagSet(command, flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&repo, "R", "", "owner/repo")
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
	case len(positional) > 1:
		return misuse(env.Stdout, command+" takes one pull request")
	case len(positional) == 1 && positional[0] == "":
		return misuse(env.Stdout, "the pull request argument is empty")
	case len(positional) == 0 && repo != "":
		return misuse(env.Stdout, "-R needs a pull request argument")
	case command == "watch" && until != watch.UntilChecks && until != watch.UntilReview && until != watch.UntilMerged:
		return misuse(env.Stdout, "--until is checks, review or merged")
	case command == "watch" && deadline <= 0:
		return misuse(env.Stdout, "--deadline must be more than zero")
	}
	arg := ""
	if len(positional) == 1 {
		arg = positional[0]
	}

	pr, err := env.Client.Resolve(ctx, arg, repo)
	if err != nil {
		return fail(env.Stdout, err)
	}
	switch command {
	case "watch":
		return watch.Run(ctx, watch.Config{
			Client: env.Client, Clock: env.Clock, Store: env.Store, Out: env.Stdout, Events: env.Events,
			Until: until, Deadline: deadline,
			AllAuthors: allAuthors, BotComments: botComments, BotsCount: botsCount,
		}, pr)
	case "reset":
		if err := env.Store.Delete(pr.URL); err != nil {
			return fail(env.Stdout, err)
		}
		_, _ = fmt.Fprintf(env.Stdout, "[reset] pr=%s\n", pr.URL)
		return exitOK
	}
	state, err := env.Client.State(ctx, pr)
	if err != nil {
		return fail(env.Stdout, err)
	}
	_, _ = fmt.Fprintln(env.Stdout, snapshot.Line(pr, state))
	return exitOK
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
