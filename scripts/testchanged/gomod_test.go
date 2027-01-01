package main

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// newRepoWithModules is a module that requires two others, which lie in folders of it:
// web uses one, report uses it only in its tests, page uses another in its place.
func newRepoWithModules(t *testing.T) (dir, goMod string) {
	t.Helper()
	dir = newRepo(t)
	goMod = "module example.com/m\n\ngo 1.26\n\nrequire (\n\texample.com/one v1.0.0\n\texample.com/one/two v1.0.0\n)\n" +
		"\nreplace (\n\texample.com/one => ./_one\n\texample.com/one/two => ./_two\n)\n"
	for name, text := range map[string]string{
		"go.mod":                         goMod,
		"_one/go.mod":                    "module example.com/one\n\ngo 1.26\n",
		"_one/one.go":                    "package one\n",
		"_two/go.mod":                    "module example.com/one/two\n\ngo 1.26\n",
		"_two/two.go":                    "package two\n",
		"internal/web/one.go":            "package web\n\nimport _ \"example.com/one\"\n",
		"internal/report/report_test.go": "package report\n\nimport _ \"example.com/m/internal/web\"\n",
		"internal/alone/alone_test.go":   "package alone_test\n\nimport _ \"example.com/one\"\n",
		"internal/page/two.go":           "package page\n\nimport _ \"example.com/one/two\"\n",
	} {
		write(t, dir, name, text)
	}
	commit(t, dir)
	return dir, goMod
}

// A test that reads go.mod runs beside the users of the new version.
func TestAffected_ATestThatReadsGoMod(t *testing.T) {
	dir, goMod := newRepoWithModules(t)
	write(t, dir, "internal/sums/sums_test.go", "package sums\n\nconst file = \"go.mod\"\n")
	commit(t, dir)
	write(t, dir, "go.mod", strings.Replace(goMod, "example.com/one/two v1.0.0", "example.com/one/two v1.1.0", 1))
	got, err := affected(dir, "HEAD", true)
	require.NoError(t, err)
	assert.Equal(t, []string{"example.com/m/internal/page", "example.com/m/internal/sums"}, got)
}

func TestAffected_AVersionOfADependency(t *testing.T) {
	const m = "example.com/m/internal/"
	for name, tc := range map[string]struct {
		old, now string
		want     []string
	}{
		"its users, also in tests only":        {"example.com/one v1.0.0", "example.com/one v1.1.0", []string{m + "alone", m + "hub", m + "report", m + "web"}},
		"not those of a longer path":           {"example.com/one/two v1.0.0", "example.com/one/two v1.1.0", []string{m + "page"}},
		"a removed one, still found above it":  {"\texample.com/one/two v1.0.0\n", "", []string{m + "page"}},
		"a comment is no change":               {"example.com/one v1.0.0", "example.com/one v1.0.0 // indirect", nil},
		"a replaced module can be all of them": {"=> ./_two", "=> ./_one/../_two", []string{everything}},
	} {
		t.Run(name, func(t *testing.T) {
			dir, goMod := newRepoWithModules(t)
			require.Contains(t, goMod, tc.old)
			write(t, dir, "go.mod", strings.Replace(goMod, tc.old, tc.now, 1))
			got, err := affected(dir, "main", false)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}

// go.sum does not know the new version yet: its users are named all the same.
func TestAffected_AVersionThatGoCannotFind(t *testing.T) {
	dir, goMod := newRepoWithModules(t)
	local := "\texample.com/one => ./_one\n"
	require.Contains(t, goMod, local)
	goMod = strings.Replace(goMod, local, "", 1)
	write(t, dir, "go.mod", goMod)
	commit(t, dir)
	write(t, dir, "go.mod", strings.Replace(goMod, "example.com/one v1.0.0", "example.com/one v1.1.0", 1))
	got, err := affected(dir, "main", false)
	require.NoError(t, err)
	assert.Contains(t, got, "example.com/m/internal/web")
	assert.Contains(t, got, "example.com/m/internal/alone", "a test uses it")
	assert.NotContains(t, got, everything)
}

func TestComesFrom(t *testing.T) {
	const m = "example.com/one/two"
	for name, tc := range map[string]struct {
		pkg, from string
		want      bool
	}{
		"the module itself":          {m, m, true},
		"a package of it":            {m + "/sub", m, true},
		"not found by go":            {m + "/sub", "", true},
		"gone, the one above has it": {m, "example.com/one", true},
		"another of the one above":   {"example.com/one/three", "example.com/one", false},
		"a name that only begins so": {m + "x", "example.com/one", false},
		"a module below it":          {m + "/sub", m + "/sub", false},
		"not found, and of another":  {"example.com/other", "", false},
	} {
		assert.Equal(t, tc.want, comesFrom(m, tc.pkg, tc.from), name)
	}
}
