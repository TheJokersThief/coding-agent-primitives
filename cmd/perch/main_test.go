package main_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// The fake gh answers "pr view" with a pull request and "api graphql" with a
// captured response.
const fakeGH = `#!/bin/sh
echo "A hint that gh writes for agents." >&2
case "$1 $2" in
"pr view") echo '{"number":12,"url":"https://github.com/o/r/pull/12"}' ;;
"api graphql") cat "$FIXTURE" ;;
*) echo "unexpected: $*" >&2; exit 1 ;;
esac
`

func TestStatusEndToEnd(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "perch")
	if out, err := exec.Command("go", "build", "-ldflags", "-X main.version=9.9.9", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v\n%s", err, out)
	}
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(fakeGH), 0o700); err != nil {
		t.Fatal(err)
	}
	fixture, err := filepath.Abs("../../internal/github/testdata/state.json")
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FIXTURE", fixture)

	out, err := exec.Command(bin, "pr", "status", "12").Output()
	want := "[snapshot] pr=https://github.com/o/r/pull/12 state=merged ci=11/11 failed=0 review=approved merge=unknown others=2\n"
	if err != nil || string(out) != want {
		t.Errorf("got %v %q", err, out)
	}

	out, err = exec.Command(bin, "--version").Output()
	if err != nil || string(out) != "perch 9.9.9\n" {
		t.Errorf("got %v %q", err, out)
	}

	var exit *exec.ExitError
	if _, err = exec.Command(bin, "nope").Output(); !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("got %v", err)
	}
}
