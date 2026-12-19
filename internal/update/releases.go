package update

import (
	"context"
	"strings"
)

// The host is part of the name, because the default host of gh can be another
// one.
const repository = "github.com/TheJokersThief/coding-agent-primitives"

// Releases reads the perch releases with gh.
type Releases struct {
	Run func(ctx context.Context, args ...string) ([]byte, error)
}

// Latest returns the tag of the latest release.
func (r Releases) Latest(ctx context.Context) (string, error) {
	out, err := r.Run(ctx, "release", "view", "-R", repository, "--json", "tagName", "--jq", ".tagName")
	return strings.TrimSpace(string(out)), err
}

// Download puts the asset and checksums.txt of a release in dir.
func (r Releases) Download(ctx context.Context, tag, asset, dir string) error {
	_, err := r.Run(ctx, "release", "download", tag, "-R", repository, "-D", dir, "-p", asset, "-p", "checksums.txt")
	return err
}
