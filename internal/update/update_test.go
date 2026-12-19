package update_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/TheJokersThief/coding-agent-primitives/internal/update"
)

// source is a release with one file, perch.
type source struct {
	tag, binary string
	badChecksum bool
	err         error
}

func (s source) Latest(context.Context) (string, error) { return s.tag, s.err }

func (s source) Download(_ context.Context, _, asset, dir string) error {
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: "perch", Mode: 0o755, Size: int64(len(s.binary))}); err != nil {
		return err
	}
	if _, err := tw.Write([]byte(s.binary)); err != nil {
		return err
	}
	if err := tw.Close(); err != nil {
		return err
	}
	if err := gz.Close(); err != nil {
		return err
	}
	sum := sha256.Sum256(buf.Bytes())
	if s.badChecksum {
		sum[0]++
	}
	if err := os.WriteFile(filepath.Join(dir, asset), buf.Bytes(), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "checksums.txt"), fmt.Appendf(nil, "%x  %s\n", sum, asset), 0o600)
}

func setup(t *testing.T, current string, s source) (*update.Updater, string) {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "perch")
	if err := os.WriteFile(exe, []byte("old"), 0o755); err != nil {
		t.Fatal(err)
	}
	return &update.Updater{Source: s, Current: current, Exe: exe, OS: "linux", Arch: "amd64", StateDir: t.TempDir()}, exe
}

func content(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestCheckComparesVersions(t *testing.T) {
	for current, want := range map[string]bool{
		"0.1.1": true, "v0.1.1": true, "0.2.0": false, "v0.2.0": false, "0.10.0": false,
		"dev": true, "v0.2.1-0.20261219-abcdef": true,
	} {
		u, exe := setup(t, current, source{tag: "v0.2.0"})
		latest, newer, err := u.Check(context.Background())
		if err != nil || latest != "0.2.0" || newer != want {
			t.Errorf("current %s: latest=%s newer=%v err=%v", current, latest, newer, err)
		}
		if content(t, exe) != "old" {
			t.Error("check changed the binary")
		}
	}
}

func TestCheckRejectsATagThatIsNotAVersion(t *testing.T) {
	u, _ := setup(t, "0.1.1", source{tag: "v1.0.0\n[end]"})
	if _, _, err := u.Check(context.Background()); err == nil {
		t.Fatal("no error")
	}
}

func TestApplyReplacesTheBinary(t *testing.T) {
	u, exe := setup(t, "0.1.1", source{tag: "v0.2.0", binary: "new"})
	if err := u.Apply(context.Background(), "0.2.0"); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(exe)
	if err != nil {
		t.Fatal(err)
	}
	if content(t, exe) != "new" || info.Mode().Perm() != 0o755 {
		t.Errorf("content %q mode %v", content(t, exe), info.Mode())
	}
}

func TestApplyKeepsTheBinaryOnABadChecksum(t *testing.T) {
	u, exe := setup(t, "0.1.1", source{tag: "v0.2.0", binary: "new", badChecksum: true})
	err := u.Apply(context.Background(), "0.2.0")
	if err == nil || !strings.Contains(err.Error(), "checksum") {
		t.Fatal(err)
	}
	left, err := os.ReadDir(filepath.Dir(exe))
	if err != nil {
		t.Fatal(err)
	}
	if content(t, exe) != "old" || len(left) != 1 {
		t.Errorf("content %q, %d files", content(t, exe), len(left))
	}
}

func TestNoticeOnceADay(t *testing.T) {
	u, _ := setup(t, "0.1.1", source{tag: "v0.2.0"})
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		after time.Duration
		want  bool
	}{{0, true}, {23 * time.Hour, false}, {25 * time.Hour, true}} {
		latest, ok := u.Notice(context.Background(), now.Add(step.after))
		if ok != step.want || (ok && latest != "0.2.0") {
			t.Errorf("after %v: %q %v", step.after, latest, ok)
		}
	}
}

func TestNoticeIsSilent(t *testing.T) {
	for name, c := range map[string]struct {
		current string
		source  source
	}{
		"offline":    {"0.1.1", source{err: errors.New("offline")}},
		"up to date": {"0.2.0", source{tag: "v0.2.0"}},
		"dev build":  {"dev", source{tag: "v0.2.0"}},
	} {
		u, _ := setup(t, c.current, c.source)
		if latest, ok := u.Notice(context.Background(), time.Now()); ok {
			t.Errorf("%s: notice for %s", name, latest)
		}
	}
}

func TestReleasesAsksGitHubDotCom(t *testing.T) {
	var calls []string
	r := update.Releases{Run: func(_ context.Context, args ...string) ([]byte, error) {
		calls = append(calls, strings.Join(args, " "))
		return []byte("v0.2.0\n"), nil
	}}
	tag, err := r.Latest(context.Background())
	if err != nil || tag != "v0.2.0" {
		t.Fatal(tag, err)
	}
	if err := r.Download(context.Background(), tag, "a.tar.gz", "/d"); err != nil {
		t.Fatal(err)
	}
	const repo = "github.com/TheJokersThief/coding-agent-primitives"
	want := []string{
		"release view -R " + repo + " --json tagName --jq .tagName",
		"release download v0.2.0 -R " + repo + " -D /d -p a.tar.gz -p checksums.txt",
	}
	if strings.Join(calls, "|") != strings.Join(want, "|") {
		t.Errorf("got %q", calls)
	}
}
