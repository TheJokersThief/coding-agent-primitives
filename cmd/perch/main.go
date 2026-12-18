// Command perch waits on GitHub pull requests for coding agents.
package main

import (
	"context"
	"os"
	"os/signal"
	"runtime/debug"
	"syscall"

	"github.com/TheJokersThief/coding-agent-primitives/internal/cli"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
)

// version is set by the release build.
var version string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := cli.Run(ctx, os.Args[1:], os.Stdout, github.New(), buildVersion())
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
