// Command perch waits on GitHub pull requests for coding agents.
package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"syscall"

	"github.com/TheJokersThief/coding-agent-primitives/internal/cli"
	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/update"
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

// updater replaces the file that runs now, also when PATH holds a link to it.
func updater(client *github.GH) *update.Updater {
	exe, err := os.Executable()
	if err == nil {
		exe, err = filepath.EvalSymlinks(exe)
	}
	if err != nil {
		return nil
	}
	return &update.Updater{
		Source: update.Releases{Run: client.Run}, Current: buildVersion(), Exe: exe,
		OS: runtime.GOOS, Arch: runtime.GOARCH, StateDir: stateDir(),
	}
}

func claude(ctx context.Context, args ...string) error {
	out, err := exec.CommandContext(ctx, "claude", args...).CombinedOutput()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return errors.New(strings.TrimSpace(string(out)))
	}
	return err
}

// version is set by the release build.
var version string

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	client := github.New()
	code := cli.Run(ctx, os.Args[1:], cli.Env{
		Stdin: os.Stdin, Stdout: os.Stdout, Client: client, Events: client, Clock: clock.Real{}, Version: buildVersion(),
		Store:         watch.Store{Dir: stateDir(), Session: os.Getenv("CLAUDE_CODE_SESSION_ID")},
		Updater:       updater(client),
		NoUpdateCheck: os.Getenv("PERCH_NO_UPDATE_CHECK") != "",
		AutoUpdate:    os.Getenv("PERCH_AUTO_UPDATE") == "1",
		Claude:        claude,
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
