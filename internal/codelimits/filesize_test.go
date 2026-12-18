// Package codelimits holds the repository-wide checks of the coding rules that
// no single package owns. It has no production code.
package codelimits

import (
	"bufio"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// maxLines is the project's limit for a hand-written Go file.
const maxLines = 255

// pending lists files that are still over the limit while another session's
// uncommitted change in them blocks the split. Each entry must go as soon as
// its file is split; the test also fails when an entry is no longer needed.
var pending = map[string]bool{}

// repoRoot finds the directory with go.mod above the test's folder.
func repoRoot(t *testing.T) string {
	t.Helper()
	dir, err := os.Getwd()
	require.NoError(t, err)
	for {
		if _, err = os.Stat(filepath.Join(dir, "go.mod")); err == nil {
			return dir
		}
		parent := filepath.Dir(dir)
		require.NotEqual(t, dir, parent, "go.mod not found above the test")
		dir = parent
	}
}

// skipped: generated or not ours (templ output, mocks, tests, dependencies,
// tool folders, the public export tree).
func skipped(rel string, d fs.DirEntry) bool {
	if d.IsDir() {
		switch d.Name() {
		case "node_modules", ".git", ".claude", ".playwright-mcp", "mocks", "oss", "log_files":
			return true
		}
		return false
	}
	return !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") || strings.HasSuffix(rel, "_templ.go")
}

func lines(t *testing.T, path string) int {
	t.Helper()
	f, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = f.Close() }()
	n := 0
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		n++
	}
	require.NoError(t, sc.Err())
	return n
}

// TestNoHandWrittenGoFileIsOverTheLimit enforces "max 255 lines per .go file".
func TestNoHandWrittenGoFileIsOverTheLimit(t *testing.T) {
	root := repoRoot(t)
	over := map[string]int{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		if skipped(filepath.ToSlash(rel), d) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		if n := lines(t, p); n > maxLines {
			over[filepath.ToSlash(rel)] = n
		}
		return nil
	})
	require.NoError(t, err)
	for rel, n := range over {
		if !pending[rel] {
			t.Errorf("%s has %d lines, the limit is %d: split it by responsibility", rel, n, maxLines)
		}
	}
	for rel := range pending {
		if _, ok := over[rel]; !ok {
			t.Errorf("%s is within the limit now: remove it from the pending list", rel)
		}
	}
}
