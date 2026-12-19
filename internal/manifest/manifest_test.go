// Package manifest checks the plugin files that each agent reads.
package manifest

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

const (
	claude      = "plugin/.claude-plugin/plugin.json"
	codex       = "plugin/.codex-plugin/plugin.json"
	antigravity = "plugin/.antigravity-plugin/plugin.json"
)

func load[T any](t *testing.T, path string) T {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("../..", path))
	if err != nil {
		t.Fatal(err)
	}
	var v T
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
	return v
}

type identity struct{ Name, Version string }

func TestManifestsShareNameAndVersion(t *testing.T) {
	want := load[identity](t, claude)
	for _, path := range []string{codex, antigravity} {
		if got := load[identity](t, path); got != want {
			t.Errorf("%s: got %v, want %v", path, got, want)
		}
	}
}

func TestReleaseSetsEveryVersion(t *testing.T) {
	type extra struct{ Type, Path, Jsonpath string }
	config := load[struct {
		Packages map[string]struct {
			Extra []extra `json:"extra-files"`
		}
	}](t, "release-please-config.json")
	for _, path := range []string{claude, codex, antigravity} {
		if !slices.Contains(config.Packages["."].Extra, extra{"json", path, "$.version"}) {
			t.Errorf("release-please does not set the version of %s", path)
		}
	}
}

func TestCodexMarketplaceNamesThePlugin(t *testing.T) {
	market := load[struct {
		Plugins []struct {
			Name     string
			Source   struct{ Source, Path string }
			Policy   struct{ Installation, Authentication string }
			Category string
		}
	}](t, ".agents/plugins/marketplace.json")
	if len(market.Plugins) != 1 {
		t.Fatalf("got %d plugins", len(market.Plugins))
	}
	p := market.Plugins[0]
	if p.Name != "perch" || p.Source.Source != "local" || p.Source.Path != "./plugin" {
		t.Errorf("got %v from %v", p.Name, p.Source)
	}
	if p.Policy.Installation == "" || p.Policy.Authentication == "" || p.Category == "" {
		t.Errorf("policy or category is missing: %v %q", p.Policy, p.Category)
	}
}

// Without an empty object, Codex loads the hooks at the default path.
func TestCodexLoadsNoHooks(t *testing.T) {
	hooks := load[map[string]any](t, codex)["hooks"]
	if object, ok := hooks.(map[string]any); !ok || len(object) != 0 {
		t.Errorf("hooks must be {}, got %v", hooks)
	}
}

func TestNoFileAtASharedDefaultPath(t *testing.T) {
	for _, path := range []string{"plugin/hooks/hooks.json", "plugin/hooks.json", "plugin/plugin.json"} {
		if _, err := os.Stat(filepath.Join("../..", path)); !os.IsNotExist(err) {
			t.Errorf("%s must not exist: another agent loads it by default", path)
		}
	}
}

func TestClaudeHookFileExists(t *testing.T) {
	m := load[struct{ Hooks string }](t, claude)
	load[map[string]any](t, filepath.Join("plugin", m.Hooks))
}

func TestAntigravityManifestHasNoUnknownField(t *testing.T) {
	allowed := []string{"$schema", "name", "displayName", "version", "description"}
	for field := range load[map[string]any](t, antigravity) {
		if !slices.Contains(allowed, field) {
			t.Errorf("unknown field %q", field)
		}
	}
}
