package hookcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// maxSessionFiles bounds how many of ~/.claude/sessions are read: one file
// per claude process, but files of crashed processes can pile up, so only
// the newest ones are read rather than giving up.
const maxSessionFiles = 200

// sessionFile is the part of ~/.claude/sessions/<pid>.json we read.
type sessionFile struct {
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
}

// SessionName returns the name Claude Code gave the session (it keeps it in
// the file of the claude process running that session), "" when none is
// found. The file is matched by session id, not by process, so the name
// follows /clear and resume like the id does. When a stale file of an
// earlier process carries the same id, the newest file wins.
func SessionName(dir, sessionID string) string {
	if dir == "" || sessionID == "" {
		return ""
	}
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return ""
	}
	type cand struct {
		path string
		mod  time.Time
	}
	cands := make([]cand, 0, len(files))
	for _, f := range files {
		if st, err := os.Stat(f); err == nil {
			cands = append(cands, cand{f, st.ModTime()})
		}
	}
	// Newest first: the live process's file beats leftovers.
	sortByModDesc(cands, func(c cand) time.Time { return c.mod })
	if len(cands) > maxSessionFiles {
		cands = cands[:maxSessionFiles]
	}
	for _, c := range cands {
		b, err := os.ReadFile(c.path) //nolint:gosec // files under the user's own ~/.claude/sessions
		if err != nil {
			continue
		}
		var s sessionFile
		if json.Unmarshal(b, &s) != nil || s.SessionID != sessionID {
			continue
		}
		return strings.TrimSpace(s.Name)
	}
	return ""
}

// sortByModDesc sorts newest first.
func sortByModDesc[T any](xs []T, mod func(T) time.Time) {
	slices.SortFunc(xs, func(a, b T) int { return mod(b).Compare(mod(a)) })
}
