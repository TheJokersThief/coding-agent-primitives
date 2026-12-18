// Command perch waits on GitHub pull requests for coding agents.
package main

import (
	"context"
	"os"
	"os/signal"
	"path/filepath"
	"runtime/debug"
	"syscall"

	"github.com/TheJokersThief/coding-agent-primitives/internal/cli"
	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

// stateDir holds what each watch reported.
func stateDir() string {
	if dir := os.Getenv("PERCH_STATE_DIR"); dir != "" {
		return dir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		dir = os.TempDir()
	}
	return filepath.Join(dir, "perch")
}

// version is set by the release build.
var version string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	client := github.New()
	code := cli.Run(ctx, os.Args[1:], cli.Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Client: client, Events: client, Clock: clock.Real{}, Version: buildVersion(),
		Store: watch.Store{Dir: stateDir(), Session: os.Getenv("CLAUDE_CODE_SESSION_ID")},
	})
	stop()
	os.Exit(code)
}

// buildVersion also covers go install, which sets no ldflags.
func buildVersion() string {
	if version != "" {
		return version
	}
	if info, ok := debug.ReadBuildInfo(); ok && info.Main.Version != "" {
		return info.Main.Version
	}
	return "dev"
}
