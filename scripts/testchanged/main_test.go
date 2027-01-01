package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newRepo is a small module: web imports release, report imports it only in its
// tests, alone imports nothing, and page's tests read a file of assets.
func newRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"go.mod":                             "module example.com/m\n\ngo 1.26\n",
		"internal/release/release.go":        "package release\n\nconst V = 1\n",
		"internal/release/testdata/one.json": "{}\n",
		"internal/web/web.go":                "package web\n\nimport (\n\t\"example.com/m/internal/release\"\n\t_ \"example.com/m/pkg/clock\"\n)\n\nconst V = release.V\n",
		"internal/hub/hub.go":                "package hub\n\nimport \"example.com/m/internal/web\"\n\nconst V = web.V\n",
		"internal/report/report.go":          "package report\n",
		"internal/report/report_test.go":     "package report_test\n\nimport _ \"example.com/m/internal/web\"\n",
		"internal/alone/alone.go":            "package alone\n",
		"internal/page/page.go":              "package page\n",
		"internal/page/page_test.go":         "package page\n\nconst script, icons = \"../../assets/app.js\", \"../../assets/icons\"\n",
		"pkg/clock/clock.go":                 "package clock\n",
		"assets/app.js":                      "1\n",
		"docs/notes.md":                      "notes\n",
		"Makefile":                           "test:\n",
	} {
		write(t, dir, name, text)
	}
	_, err := run(dir, "git", "init", "-q", "-b", "main")
	require.NoError(t, err)
	commit(t, dir)
	return dir
}

func commit(t *testing.T, dir string) {
	t.Helper()
	_, err := run(dir, "git", "add", "-A")
	require.NoError(t, err)
	_, err = run(dir, "git", "-c", "user.name=alice", "-c", "user.email=alice@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "work")
	require.NoError(t, err)
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	p := filepath.Join(dir, name)
	require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o750))
	require.NoError(t, os.WriteFile(p, []byte(text), 0o600))
}

func TestAffected(t *testing.T) {
	const m = "example.com/m/internal/"
	release := []string{m + "hub", m + "release", m + "report", m + "web"}
	for name, tc := range map[string]struct {
		file string
		want []string
	}{
		"one package and all that import it":   {"internal/release/release.go", release},
		"a new file of a package":              {"internal/release/more.go", release},
		"a file below a package":               {"internal/release/testdata/one.json", release},
		"a package nobody imports":             {"internal/alone/alone.go", []string{m + "alone"}},
		"a file that a test reads":             {"assets/app.js", []string{m + "page"}},
		"a file in a folder that a test reads": {"assets/icons/set/one.svg", []string{m + "page"}},
		"a shared package and its importers":   {"pkg/clock/clock.go", []string{m + "hub", m + "report", m + "web", "example.com/m/pkg/clock"}},
		"a new go version":                     {"go.mod", []string{everything}},
		"the Makefile":                         {"Makefile", nil},
		"the sums alone":                       {"go.sum", nil},
		"a document":                           {"docs/notes.md", nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			text := "package release\n\nconst W = 2\n"
			switch filepath.Ext(tc.file) {
			case ".mod":
				text = "module example.com/m\n\ngo 1.27\n"
			case ".go":
				if tc.file != "internal/release/more.go" {
					text = "package " + filepath.Base(filepath.Dir(tc.file)) + "\n\nconst V = 2\n"
				}
			}
			write(t, dir, tc.file, text)
			got, err := affected(dir, "main", false)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// What does not use a shared package is not tested for a change of it.
func TestAffected_ASharedPackageIsNotEverything(t *testing.T) {
	dir := newRepo(t)
	require.NoError(t, os.Remove(filepath.Join(dir, "internal", "report", "report_test.go")))
	commit(t, dir)
	write(t, dir, "pkg/clock/clock.go", "package clock\n\nconst V = 2\n")
	got, err := affected(dir, "main", false)
	require.NoError(t, err)
	assert.Contains(t, got, "example.com/m/pkg/clock")
	assert.Contains(t, got, "example.com/m/internal/web")
	assert.NotContains(t, got, "example.com/m/internal/report")
	assert.NotContains(t, got, everything)
}

// A file that only a test reads is in no code: what imports the package does not see it.
func TestAffected_AFileThatATestReadsIsNotForImporters(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "internal/book/book.go", "package book\n\nimport _ \"example.com/m/internal/page\"\n")
	commit(t, dir)
	_, err := run(dir, "git", "checkout", "-q", "-b", "work")
	require.NoError(t, err)
	write(t, dir, "assets/app.js", "2\n")
	got, err := affected(dir, "main", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/internal/page"}, got)

	write(t, dir, "internal/page/page.go", "package page\n\nconst V = 1\n")
	got, err = affected(dir, "main", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/internal/book", "example.com/m/internal/page"}, got)
}

// A test that builds a program of the repository sees a change of all that is in it.
func TestAffected_AProgramThatATestBuilds(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "cmd/tool/main.go", "package main\n\nimport _ \"example.com/m/internal/alone\"\n\nfunc main() {}\n")
	write(t, dir, "internal/runs/runs_test.go", "package runs\n\nconst tool = \"../../cmd/tool\"\n")
	commit(t, dir)
	_, err := run(dir, "git", "checkout", "-q", "-b", "work")
	require.NoError(t, err)
	write(t, dir, "internal/alone/alone.go", "package alone\n\nconst V = 1\n")
	const m = "example.com/m/"
	got, err := affected(dir, "main", true)
	require.NoError(t, err)
	assert.Equal(t, []string{m + "cmd/tool", m + "internal/alone", m + "internal/runs"}, got)
	got, err = affected(dir, "main", false)
	require.NoError(t, err)
	assert.Equal(t, []string{m + "cmd/tool", m + "internal/alone"}, got, "make test-changed does not wait for them")
}

// The files of the build are in no package, but a test may read them.
func TestAffected_ATestThatReadsAFileOfTheBuild(t *testing.T) {
	for _, file := range []string{"go.sum", "Makefile"} {
		dir := newRepo(t)
		write(t, dir, "internal/sums/sums_test.go", "package sums\n\nconst file = \""+file+"\"\n")
		commit(t, dir)
		write(t, dir, file, "# other\n")
		got, err := affected(dir, "HEAD", true)
		require.NoError(t, err)
		assert.Equal(t, []string{"example.com/m/internal/sums"}, got, file)
		got, err = affected(dir, "HEAD", false)
		require.NoError(t, err)
		assert.Empty(t, got, "make test-changed does not run them")
	}
}

func TestAffected_ACommitThatIsNotOnTheBaseYet(t *testing.T) {
	dir := newRepo(t)
	_, err := run(dir, "git", "checkout", "-q", "-b", "work")
	require.NoError(t, err)
	write(t, dir, "internal/alone/alone.go", "package alone\n\nconst V = 1\n")
	commit(t, dir)
	got, err := affected(dir, "main", false)
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/internal/alone"}, got)
}

func TestAffected_NothingChangedOrARemovedPackage(t *testing.T) {
	dir := newRepo(t)
	got, err := affected(dir, "main", false)
	require.NoError(t, err)
	assert.Empty(t, got)

	require.NoError(t, os.RemoveAll(filepath.Join(dir, "internal", "alone")))
	got, err = affected(dir, "main", false)
	require.NoError(t, err)
	assert.Equal(t, []string{everything}, got)

	// Below another package it is still a package that is gone.
	dir = newRepo(t)
	write(t, dir, "internal/web/sub/sub.go", "package sub\n")
	commit(t, dir)
	require.NoError(t, os.RemoveAll(filepath.Join(dir, "internal", "web", "sub")))
	got, err = affected(dir, "main", false)
	require.NoError(t, err)
	assert.Equal(t, []string{everything}, got)

	_, err = affected(dir, "no-such-branch", false)
	assert.Error(t, err, "without the base there is no answer, not an empty one")
}
