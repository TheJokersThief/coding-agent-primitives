// Package update finds a newer perch release and installs it.
package update

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Source is where releases come from.
type Source interface {
	// Latest returns the tag of the latest release.
	Latest(ctx context.Context) (string, error)
	// Download puts the asset and checksums.txt of a release in dir.
	Download(ctx context.Context, tag, asset, dir string) error
}

// Updater updates one perch binary.
type Updater struct {
	Source   Source
	Current  string // version of the running binary
	Exe      string // path of the binary to replace
	OS, Arch string
	StateDir string
}

const (
	checkEvery   = 24 * time.Hour
	checkTimeout = 3 * time.Second
	maxBinary    = 100 << 20
)

// parse reads a release version. A pseudo-version or a dev build is not one.
func parse(v string) (n [3]int, ok bool) {
	parts := strings.Split(strings.TrimPrefix(v, "v"), ".")
	if len(parts) != 3 {
		return n, false
	}
	for i, part := range parts {
		x, err := strconv.Atoi(part)
		if err != nil || x < 0 {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

func less(a, b [3]int) bool {
	for i := range a {
		if a[i] != b[i] {
			return a[i] < b[i]
		}
	}
	return false
}

// Check returns the latest version and whether it replaces the current one.
func (u *Updater) Check(ctx context.Context) (latest string, newer bool, err error) {
	tag, err := u.Source.Latest(ctx)
	if err != nil {
		return "", false, err
	}
	to, ok := parse(tag)
	if !ok {
		return "", false, fmt.Errorf("the latest release tag %q is not a version", tag)
	}
	from, ok := parse(u.Current)
	return strings.TrimPrefix(tag, "v"), !ok || less(from, to), nil
}

// Notice returns a newer version, at most one time a day. It never fails: a
// check that cannot run must not disturb the command that asked.
func (u *Updater) Notice(ctx context.Context, now time.Time) (string, bool) {
	if _, ok := parse(u.Current); !ok {
		return "", false
	}
	stamp := filepath.Join(u.StateDir, "update-check")
	if data, err := os.ReadFile(stamp); err == nil {
		last, err := time.Parse(time.RFC3339, string(data))
		if err == nil && now.Sub(last) < checkEvery {
			return "", false
		}
	}
	// Record the attempt first, so that an unreachable GitHub does not delay
	// every later command.
	if os.MkdirAll(u.StateDir, 0o700) != nil || os.WriteFile(stamp, []byte(now.Format(time.RFC3339)), 0o600) != nil {
		return "", false
	}
	ctx, cancel := context.WithTimeout(ctx, checkTimeout)
	defer cancel()
	latest, newer, err := u.Check(ctx)
	return latest, err == nil && newer
}

// Apply replaces the binary with the one from the release of version.
func (u *Updater) Apply(ctx context.Context, version string) error {
	dir, err := os.MkdirTemp("", "perch-update-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(dir) }()
	asset := fmt.Sprintf("perch_%s_%s_%s.tar.gz", version, u.OS, u.Arch)
	if err := u.Source.Download(ctx, "v"+version, asset, dir); err != nil {
		return err
	}
	if err := verify(dir, asset); err != nil {
		return err
	}
	return replace(u.Exe, filepath.Join(dir, asset))
}

func verify(dir, asset string) error {
	sums, err := os.ReadFile(filepath.Join(dir, "checksums.txt"))
	if err != nil {
		return err
	}
	data, err := os.ReadFile(filepath.Join(dir, asset))
	if err != nil {
		return err
	}
	sum := sha256.Sum256(data)
	for line := range strings.SplitSeq(string(sums), "\n") {
		if f := strings.Fields(line); len(f) == 2 && f[1] == asset {
			if f[0] != hex.EncodeToString(sum[:]) {
				return errors.New("the checksum of " + asset + " does not match")
			}
			return nil
		}
	}
	return errors.New("checksums.txt does not list " + asset)
}

// replace writes beside the binary and renames, so that a stopped update leaves
// the old binary whole and a running perch is not disturbed.
func replace(exe, archive string) (err error) {
	file, err := os.Open(archive)
	if err != nil {
		return err
	}
	defer func() { _ = file.Close() }()
	gz, err := gzip.NewReader(file)
	if err != nil {
		return err
	}
	tr := tar.NewReader(gz)
	for {
		header, err := tr.Next()
		if err != nil {
			return fmt.Errorf("no perch in the archive: %w", err)
		}
		if header.Name == "perch" && header.Typeflag == tar.TypeReg {
			break
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(exe), ".perch-new-*")
	if err != nil {
		return err
	}
	defer func() {
		_ = tmp.Close()
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()
	// One byte more than the limit shows a binary that would be cut short.
	n, err := io.Copy(tmp, io.LimitReader(tr, maxBinary+1))
	if err != nil {
		return err
	}
	if n > maxBinary {
		return errors.New("perch in the archive is too large")
	}
	if err := tmp.Chmod(0o755); err != nil {
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), exe)
}
