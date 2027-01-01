package codelimits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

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

// TestNoHandWrittenGoFileIsOverTheLimit enforces "max 255 lines per .go file" here.
func TestNoHandWrittenGoFileIsOverTheLimit(t *testing.T) {
	found, err := Lines(repoRoot(t))
	require.NoError(t, err)
	require.Empty(t, found, strings.Join(found, "\n"))
}

// put writes a file below root, with its folders.
func put(t *testing.T, root, rel, text string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
}

func TestLines(t *testing.T) {
	long := func(n int) string { return strings.Repeat("//\n", n) }
	for name, c := range map[string]struct {
		file, text, list string
		want             string
	}{
		"a test of 300":              {"a/b_test.go", long(300), "", "a/b_test.go has 300 lines, the limit is 255"},
		"at the limit":               {"a/b_test.go", long(255), "", ""},
		"one over":                   {"a/b.go", long(256), "", "a/b.go has 256 lines"},
		"no newline at the end":      {"a/b.go", long(255) + "//", "", "a/b.go has 256 lines"},
		"made by templ":              {"a/b_templ.go", long(300), "", ""},
		"a mock":                     {"a/mocks/b.go", long(300), "", ""},
		"listed":                     {"a/b_test.go", long(300), "a/b_test.go 300\n", ""},
		"listed and grown":           {"a/b_test.go", long(301), "a/b_test.go 300\n", "a/b_test.go has 301 lines, the limit is 300"},
		"listed and split":           {"a/b_test.go", long(200), "a/b_test.go 300\n", "a/b_test.go is within the limit now, or gone"},
		"listed and gone":            {"a/c.go", "", "# why\n\na/b_test.go 300\n", "a/b_test.go is within the limit now, or gone"},
		"one line longer than 64 kB": {"a/b.go", strings.Repeat("x", 1<<17), "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := t.TempDir()
			put(t, root, c.file, c.text)
			if c.list != "" {
				put(t, root, longFile, c.list)
			}
			found, err := Lines(root)
			require.NoError(t, err)
			if c.want == "" {
				require.Empty(t, found)
				return
			}
			require.Len(t, found, 1)
			require.Contains(t, found[0], c.want)
		})
	}
}

func TestLines_AListThatCannotBeRead(t *testing.T) {
	for _, text := range []string{"a.go\n", "a.go many\n", "a.go 300 lines\n"} {
		root := t.TempDir()
		put(t, root, longFile, text)
		_, err := Lines(root)
		require.ErrorContains(t, err, longFile, text)
	}
}

// The checks are of use only where they run by themselves.
func TestMakeRunsTheChecks(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(repoRoot(t), "Makefile"))
	require.NoError(t, err)
	for _, target := range []string{"\nlint:", "\ntest-changed:", "\npr-rules:"} {
		_, recipe, ok := strings.Cut(string(raw), target)
		require.True(t, ok, target)
		recipe, _, _ = strings.Cut(recipe, "\n\n")
		require.Contains(t, recipe, "$(CODE_RULES)", target)
	}
	require.Contains(t, string(raw), "CODE_RULES := go run ./internal/codelimits/check")
}
