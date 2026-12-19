package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os/exec"
	"strings"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/safe"
)

const (
	marketplace = "coding-agent-primitives"
	plugin      = "perch@" + marketplace
)

// selfUpdate installs the latest release over the running binary, then updates
// the Claude Code plugin, which has the same version.
func selfUpdate(ctx context.Context, args []string, env Env) int {
	flags := flag.NewFlagSet("update", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	check := flags.Bool("check", false, "")
	switch err := flags.Parse(args); {
	case errors.Is(err, flag.ErrHelp):
		return help(env.Stdout)
	case err != nil:
		return misuse(env.Stdout, err.Error())
	case flags.NArg() > 0:
		return misuse(env.Stdout, "update takes no arguments")
	}
	if env.Updater == nil {
		return updateFailed(env.Stdout, errors.New("cannot find the running binary"))
	}

	latest, newer, err := env.Updater.Check(ctx)
	if err != nil {
		return updateFailed(env.Stdout, err)
	}
	status := ""
	if !newer {
		status = " status=up_to_date"
	}
	_, _ = fmt.Fprintf(env.Stdout, "[update] current=%s latest=%s%s\n", current(env), latest, status)
	if !newer || *check {
		return exitOK
	}
	if err := env.Updater.Apply(ctx, latest); err != nil {
		return updateFailed(env.Stdout, err)
	}
	_, _ = fmt.Fprintf(env.Stdout, "[updated] version=%s\n", latest)
	UpdatePlugin(ctx, env.Stdout, env.Claude)
	return exitOK
}

// UpdatePlugin reports what happened. A failure does not undo the new binary,
// so it is a warning.
func UpdatePlugin(ctx context.Context, stdout io.Writer, claude func(context.Context, ...string) error) {
	err := claude(ctx, "plugin", "marketplace", "update", marketplace)
	if err == nil {
		err = claude(ctx, "plugin", "update", plugin)
	}
	switch {
	case err == nil:
		_, _ = fmt.Fprint(stdout, "[plugin] status=updated\nNEXT: restart open Claude Code sessions to load the new plugin\n")
	case errors.Is(err, exec.ErrNotFound):
		_, _ = fmt.Fprint(stdout, "[plugin] status=skipped reason=\"claude is not on PATH\"\n")
	default:
		_, _ = fmt.Fprintf(stdout, "[warn] code=plugin_not_updated msg=\"%s\"\nNEXT: run claude plugin update %s\n",
			safe.Line(err.Error(), maxMessage), plugin)
	}
}

// autoUpdateTimeout keeps a slow download from holding the watch back.
const autoUpdateTimeout = time.Minute

// notice tells the agent about a newer release, at most one time a day, and
// installs it if the user asked for that. It never stops the watch.
func notice(ctx context.Context, env Env) {
	if env.Updater == nil || env.NoUpdateCheck {
		return
	}
	latest, ok := env.Updater.Notice(ctx, env.Clock.Now())
	if !ok {
		return
	}
	_, _ = fmt.Fprintf(env.Stdout, "[update] current=%s latest=%s\n", current(env), latest)
	if !env.AutoUpdate {
		_, _ = fmt.Fprint(env.Stdout, "NEXT: tell the user; run perch update only after they agree\n")
		return
	}
	ctx, cancel := context.WithTimeout(ctx, autoUpdateTimeout)
	defer cancel()
	if err := env.Updater.Apply(ctx, latest); err != nil {
		_, _ = fmt.Fprintf(env.Stdout, "[warn] code=update_failed msg=\"%s\"\n", safe.Line(err.Error(), maxMessage))
		return
	}
	_, _ = fmt.Fprintf(env.Stdout, "[updated] version=%s\n", latest)
	UpdatePlugin(ctx, env.Stdout, env.Claude)
}

func current(env Env) string { return strings.TrimPrefix(env.Version, "v") }

func updateFailed(stdout io.Writer, err error) int {
	printError(stdout, "update_failed", err.Error(), "report this to the user; the installed perch did not change")
	return exitError
}
