package sessionrelay

import (
	"os"
	"path/filepath"
	"strings"
)

// CodexFoldersPath is the file `iamhero codex on <dir>...` writes: one
// folder per line, same format as the Pi allowlist.
func CodexFoldersPath(home string) string {
	return filepath.Join(home, ".config", "iamhero", "codex-folders")
}

// SetCodexFolders replaces the list of folders whose Codex threads the
// runner serves. An empty list removes the file, which serves every
// thread again.
func SetCodexFolders(path string, dirs []string) error {
	if len(dirs) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(strings.Join(dirs, "\n")+"\n"), 0o600)
}

// folders returns the folders the channel is limited to: Cwds when set
// (tests), else the file, read on every call so `iamhero codex on <dir>`
// takes effect without a restart. Empty means no limit.
func (l *CodexLink) folders() []string {
	if len(l.Cwds) > 0 {
		return l.Cwds
	}
	if l.FoldersFile == "" {
		return nil
	}
	return LoadPiAllow(l.FoldersFile)
}

// inFolders says whether cwd is inside the limit (always, without one).
// The match is on whole path elements, like the Pi allowlist.
func (l *CodexLink) inFolders(cwd string) bool {
	dirs := l.folders()
	return len(dirs) == 0 || PiAllowed(dirs, cwd)
}

// limit keeps the threads inside the folders.
func (l *CodexLink) limit(ts []CodexThread) []CodexThread {
	out := make([]CodexThread, 0, len(ts))
	for _, t := range ts {
		if l.inFolders(t.Cwd) {
			out = append(out, t)
		}
	}
	return out
}
