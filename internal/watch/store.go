package watch

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// saved is what a session already reported for one pull request.
type saved struct {
	Head     string          `json:"head"`
	HeadSeen time.Time       `json:"head_seen"`
	State    string          `json:"state"`
	Draft    bool            `json:"draft"`
	Conflict bool            `json:"conflict"`
	Failed   map[string]bool `json:"failed"`
	CIDone   bool            `json:"ci_done"`
	Reviews  map[string]bool `json:"reviews"`
	Comments map[string]bool `json:"comments"`
	Quiet    int             `json:"quiet"`
	Polling  string          `json:"polling"` // why there are no events
}

// Store keeps the saved state of each pull request for one agent session.
type Store struct {
	Dir, Session string
}

func (s Store) path(url string) string {
	sum := sha256.Sum256([]byte(s.Session + "\x00" + url))
	return filepath.Join(s.Dir, hex.EncodeToString(sum[:16])+".json")
}

// load returns false if there is nothing saved. A damaged file counts as
// nothing, so that it cannot stop every later run.
func (s Store) load(url string) (saved, bool) {
	var v saved
	data, err := os.ReadFile(s.path(url))
	if err != nil || json.Unmarshal(data, &v) != nil {
		return saved{}, false
	}
	return v, true
}

// save replaces the file in one step, so that a stopped run leaves no half file.
func (s Store) save(url string, v saved) error {
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	tmp := s.path(url) + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.path(url))
}

// Delete forgets a pull request.
func (s Store) Delete(url string) error {
	if err := os.Remove(s.path(url)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return nil
}
