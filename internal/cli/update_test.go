package cli_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/TheJokersThief/coding-agent-primitives/internal/cli"
	"github.com/TheJokersThief/coding-agent-primitives/internal/clock"
	"github.com/TheJokersThief/coding-agent-primitives/internal/github"
	"github.com/TheJokersThief/coding-agent-primitives/internal/update"
	"github.com/TheJokersThief/coding-agent-primitives/internal/watch"
)

// release has a latest tag and no files.
type release struct {
	tag   string
	err   error
	files bool
}

func (r release) Latest(context.Context) (string, error) { return r.tag, r.err }
func (r release) Download(_ context.Context, _, asset, dir string) error {
	if !r.files {
		return errors.New("no files")
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "perch", Mode: 0o755, Size: 3}); err != nil {
		return err
	}
	_, werr := tw.Write([]byte("new"))
	if err := errors.Join(werr, tw.Close(), gz.Close()); err != nil {
		return err
	}
	sums := fmt.Appendf(nil, "%x  %s\n", sha256.Sum256(buf.Bytes()), asset)
	return errors.Join(os.WriteFile(filepath.Join(dir, asset), buf.Bytes(), 0o600),
		os.WriteFile(filepath.Join(dir, "checksums.txt"), sums, 0o600))
}

type updateCase struct {
	current string
	source  release
	claude  error
	optOut  bool
	auto    bool
	exe     string
	calls   []string
	state   string
}

func (c *updateCase) run(t *testing.T, args ...string) (int, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "perch")
	c.exe = exe
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c.state == "" {
		c.state = t.TempDir()
	}
	merged := github.State{State: "MERGED"}
	var out strings.Builder
	code := cli.Run(context.Background(), args, cli.Env{
		Stdout: &out, Clock: clock.Real{}, Version: c.current,
		Client:        &github.Fake{PRs: map[string]github.PR{"12": {URL: url}}, States: map[string]github.State{url: merged}},
		Store:         watch.Store{Dir: c.state, Session: "s"},
		Updater:       &update.Updater{Source: c.source, Current: c.current, Exe: exe, StateDir: c.state},
		NoUpdateCheck: c.optOut,
		AutoUpdate:    c.auto,
		Claude: func(_ context.Context, args ...string) error {
			c.calls = append(c.calls, strings.Join(args, " "))
			return c.claude
		},
	})
	return code, out.String()
}

func TestUpdateCheck(t *testing.T) {
	c := &updateCase{current: "0.1.1", source: release{tag: "v0.2.0"}}
	if code, out := c.run(t, "update", "--check"); code != 0 || out != "[update] current=0.1.1 latest=0.2.0\n" {
		t.Errorf("got %d %q", code, out)
	}
	c = &updateCase{current: "v0.2.0", source: release{tag: "v0.2.0"}}
	want := "[update] current=0.2.0 latest=0.2.0 status=up_to_date\n"
	if code, out := c.run(t, "update"); code != 0 || out != want || len(c.calls) != 0 {
		t.Errorf("got %d %q %v", code, out, c.calls)
	}
}

func TestUpdateFailureIsAnError(t *testing.T) {
	for name, source := range map[string]release{"lookup": {err: errors.New("offline")}, "download": {tag: "v0.2.0"}} {
		c := &updateCase{current: "0.1.1", source: source}
		code, out := c.run(t, "update")
		if code != 1 || !strings.Contains(out, "[error] code=update_failed ") || len(c.calls) != 0 {
			t.Errorf("%s: got %d %q %v", name, code, out, c.calls)
		}
	}
}

func TestUpdateUsage(t *testing.T) {
	c := &updateCase{current: "0.1.1"}
	for _, args := range [][]string{{"update", "now"}, {"update", "--nope"}} {
		if code, out := c.run(t, args...); code != 2 || !strings.HasPrefix(out, "[error] code=usage ") {
			t.Errorf("%v: got %d %q", args, code, out)
		}
	}
}

func TestWatchReportsANewerReleaseOnce(t *testing.T) {
	c := &updateCase{current: "0.1.1", source: release{tag: "v0.2.0"}}
	want := "[update] current=0.1.1 latest=0.2.0\nNEXT: tell the user; run perch update only after they agree\n"
	if _, out := c.run(t, "pr", "watch", "12"); !strings.HasPrefix(out, want) {
		t.Errorf("first: %q", out)
	}
	if _, out := c.run(t, "pr", "watch", "12"); strings.Contains(out, "[update]") {
		t.Errorf("second: %q", out)
	}
}

func TestWatchWithoutANotice(t *testing.T) {
	for name, c := range map[string]*updateCase{
		"opt out": {current: "0.1.1", source: release{tag: "v0.2.0"}, optOut: true},
		"offline": {current: "0.1.1", source: release{err: errors.New("offline")}},
	} {
		if code, out := c.run(t, "pr", "watch", "12"); code != 0 || strings.Contains(out, "[update]") || strings.Contains(out, "[error]") {
			t.Errorf("%s: got %d %q", name, code, out)
		}
	}
}

func TestWatchUpdatesItselfWhenAsked(t *testing.T) {
	for name, tc := range map[string]struct {
		c      *updateCase
		binary string
		want   string
	}{
		"opted in": {&updateCase{current: "0.1.1", source: release{tag: "v0.2.0", files: true}, auto: true},
			"new", "[update] current=0.1.1 latest=0.2.0\n[updated] version=0.2.0\n[plugin] status=updated\n"},
		"download fails": {&updateCase{current: "0.1.1", source: release{tag: "v0.2.0"}, auto: true},
			"old", "[update] current=0.1.1 latest=0.2.0\n[warn] code=update_failed "},
		"check off wins": {&updateCase{current: "0.1.1", source: release{tag: "v0.2.0", files: true}, auto: true, optOut: true},
			"old", "[snapshot]"},
		"not opted in": {&updateCase{current: "0.1.1", source: release{tag: "v0.2.0", files: true}},
			"old", "[update] current=0.1.1 latest=0.2.0\nNEXT: "},
	} {
		code, out := tc.c.run(t, "pr", "watch", "12")
		binary, err := os.ReadFile(tc.c.exe)
		if err != nil {
			t.Fatal(err)
		}
		if code != 0 || !strings.HasPrefix(out, tc.want) || string(binary) != tc.binary || !strings.Contains(out, "[end]") {
			t.Errorf("%s: got %d %q binary %q", name, code, out, binary)
		}
	}
}

func TestPluginUpdate(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"updated": {nil, "[plugin] status=updated\nNEXT: restart open Claude Code sessions to load the new plugin\n"},
		"absent":  {exec.ErrNotFound, "[plugin] status=skipped reason=\"claude is not on PATH\"\n"},
		"failed":  {errors.New("not installed"), "[warn] code=plugin_not_updated msg=\"not installed\"\n"},
	} {
		var out strings.Builder
		var calls []string
		cli.UpdatePlugin(context.Background(), &out, func(_ context.Context, args ...string) error {
			calls = append(calls, strings.Join(args, " "))
			return tc.err
		})
		if !strings.HasPrefix(out.String(), tc.want) {
			t.Errorf("%s: got %q", name, out.String())
		}
		if name == "updated" && strings.Join(calls, "|") !=
			"plugin marketplace update coding-agent-primitives|plugin update perch@coding-agent-primitives" {
			t.Errorf("calls %q", calls)
		}
	}
}
