package main

import (
	"os"
	"path"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBrowserSpecs(t *testing.T) {
	const card, task, health = "tests/card.spec.ts", "tests/task.spec.ts", "tests/health.spec.ts"
	for name, tc := range map[string]struct {
		file               string
		want, bare, shared []string
	}{
		"a template":                {"internal/release/views/card.templ", []string{card}, nil, nil},
		"its generated code":        {"internal/release/views/card_templ.go", []string{card}, nil, nil},
		"a folder":                  {"internal/task/views/sub/row.templ", []string{task}, nil, nil},
		"a script of two specs":     {"static/js/app.js", []string{card, task}, nil, nil},
		"a template nobody covers":  {"internal/release/views/task.templ", nil, []string{"internal/release/views/task.templ"}, nil},
		"a Go test of the views":    {"internal/task/views/row_test.go", nil, nil, nil},
		"a spec":                    {"tests/playwright/tests/health.spec.ts", []string{health}, nil, nil},
		"what all specs use":        {"tests/playwright/tests/helpers.ts", nil, nil, []string{"tests/playwright/tests/helpers.ts"}},
		"the settings of the suite": {"tests/playwright/playwright.config.ts", nil, nil, []string{"tests/playwright/playwright.config.ts"}},
		"another tool of the suite": {"tests/playwright/smoke/main.mts", nil, nil, nil},
		"code without a view":       {"internal/release/release.go", nil, nil, nil},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			write(t, dir, "tests/playwright/"+card, "// covers: internal/release/views/card* static/js/app.js\n")
			write(t, dir, "tests/playwright/"+task, "// covers: internal/task/views static/js/app.js\n")
			write(t, dir, "tests/playwright/"+health, "// covers nothing that a view draws\n")
			commit(t, dir)
			_, err := run(dir, "git", "checkout", "-q", "-b", "work")
			require.NoError(t, err)
			write(t, dir, tc.file, "changed\n")
			got, bare, shared, err := browserSpecs(dir, "main")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			assert.Equal(t, tc.bare, bare)
			assert.Equal(t, tc.shared, shared)
		})
	}
}

// A helper that every spec uses does not start the whole suite: the night has it.
func TestBrowserSpecs_WhatAllUse(t *testing.T) {
	dir := newRepo(t)
	write(t, dir, "tests/playwright/tests/card.spec.ts", "// covers: internal/release/views\n")
	write(t, dir, "tests/playwright/tests/task.spec.ts", "// covers: internal/task/views\n")
	commit(t, dir)
	_, err := run(dir, "git", "checkout", "-q", "-b", "work")
	require.NoError(t, err)
	write(t, dir, "tests/playwright/tests/helpers.ts", "changed\n")
	write(t, dir, "internal/release/views/card.templ", "changed\n")
	t.Chdir(dir)
	assert.Equal(t, "tests/card.spec.ts\n", printed(t, func() error { return printSpecs("main") }))
}

func printed(t *testing.T, print func() error) string {
	t.Helper()
	old := os.Stdout
	defer func() { os.Stdout = old }()
	name := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(name) //nolint:gosec // a file of the test
	require.NoError(t, err)
	os.Stdout = f
	require.NoError(t, print())
	require.NoError(t, f.Close())
	out, err := os.ReadFile(name) //nolint:gosec // a file of the test
	require.NoError(t, err)
	return string(out)
}

// Every spec of this repository says what it covers, and what it names is there.
func TestBrowserSpecs_TheirPathsExist(t *testing.T) {
	const root = "../.."
	specs, err := filepath.Glob(filepath.Join(root, suiteDir, "tests", "*.spec.ts"))
	require.NoError(t, err)
	require.NotEmpty(t, specs)
	for _, s := range specs {
		text, err := os.ReadFile(s) //nolint:gosec // files of this repository
		require.NoError(t, err)
		first, _, _ := strings.Cut(string(text), "\n")
		if first == "// covers nothing that a view draws" {
			continue
		}
		list, ok := strings.CutPrefix(first, covers)
		require.True(t, ok, "%s: the first line is \"%s<paths>\"", path.Base(s), covers)
		for _, p := range strings.Fields(list) {
			found, err := filepath.Glob(filepath.Join(root, p))
			require.NoError(t, err)
			assert.NotEmpty(t, found, "%s covers %s, which is not there", path.Base(s), p)
		}
	}
}
