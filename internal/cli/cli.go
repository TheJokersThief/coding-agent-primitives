// Package cli is the perch command tree. An agent reads stdout, so results and
// errors both go there.
package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"strings"
	"unicode"

	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/snapshot"
)

const usage = `perch waits on GitHub pull requests for coding agents.

Usage:
  perch pr status [pr] [-R owner/repo]   Print the state of a pull request.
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

// Run executes one command and returns the exit code.
func Run(ctx context.Context, args []string, stdout io.Writer, client github.Client, version string) int {
	switch {
	case len(args) == 0 || isHelp(args[0]):
		return help(stdout)
	case args[0] == "--version":
		_, _ = fmt.Fprintf(stdout, "perch %s\n", version)
		return exitOK
	case args[0] != "pr":
		return misuse(stdout, "unknown command "+args[0])
	case len(args) == 1 || isHelp(args[1]):
		return help(stdout)
	case args[1] != "status":
		return misuse(stdout, "unknown command pr "+args[1])
	}
	return status(ctx, args[2:], stdout, client)
}

func isHelp(arg string) bool { return arg == "help" || arg == "-h" || arg == "--help" }

func help(stdout io.Writer) int {
	_, _ = io.WriteString(stdout, usage)
	return exitOK
}

func status(ctx context.Context, args []string, stdout io.Writer, client github.Client) int {
	var repo string
	flags := flag.NewFlagSet("status", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	flags.StringVar(&repo, "R", "", "owner/repo")

	positional, err := parse(flags, args)
	switch {
	case errors.Is(err, flag.ErrHelp):
		return help(stdout)
	case err != nil:
		return misuse(stdout, err.Error())
	case len(positional) > 1:
		return misuse(stdout, "status takes one pull request")
	case len(positional) == 1 && positional[0] == "":
		return misuse(stdout, "the pull request argument is empty")
	case len(positional) == 0 && repo != "":
		return misuse(stdout, "-R needs a pull request argument")
	}
	arg := ""
	if len(positional) == 1 {
		arg = positional[0]
	}

	pr, err := client.Resolve(ctx, arg, repo)
	if err != nil {
		return fail(stdout, err)
	}
	state, err := client.State(ctx, pr)
	if err != nil {
		return fail(stdout, err)
	}
	_, _ = fmt.Fprintln(stdout, snapshot.Line(pr, state))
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

var next = map[string]string{
	github.CodeAuth:      "run: gh auth login",
	github.CodeNotFound:  "give the URL of an open pull request, or add -R owner/repo",
	github.CodeGHMissing: "install gh: https://cli.github.com",
	github.CodeGHFailed:  "read msg, correct the cause, then run the command again",
}

func fail(stdout io.Writer, err error) int {
	e := &github.Error{Code: github.CodeGHFailed, Message: err.Error()}
	errors.As(err, &e)
	printError(stdout, e.Code, e.Message, next[e.Code])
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
	clean := []rune(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsGraphic(r) || r == '"':
			return -1
		}
		return r
	}, message))
	if len(clean) > maxMessage {
		clean = clean[:maxMessage]
	}
	_, _ = fmt.Fprintf(stdout, "[error] code=%s msg=\"%s\"\nNEXT: %s\n", code, string(clean), nextStep)
}
