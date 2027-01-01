package main

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A session runs the slow tests of a package when it changed that package itself, or a
// script that lies there or that they name, and not for a change of what the package imports.
func TestNightOf(t *testing.T) {
	for name, tc := range map[string]struct {
		file string
		want []string
	}{
		"a file elsewhere that they name": {".hooks/remind.sh", []string{"./scripts"}},
		"the package above":               {"pkg/clock/clock.go", []string{"./pkg/clock/zone"}},
		"a program that they build":       {"internal/web/web.go", []string{"./scripts"}},
		"a file of the build":             {"Makefile", nil},
		"a script beside them":            {"scripts/deploy.sh", []string{"./scripts"}},
		"a test of them":                  {"scripts/deploy_test.go", []string{"./scripts"}},
		"a text for people":               {"scripts/README.md", nil},
		"what the package imports":        {"internal/alone/alone.go", nil},
		"a folder below":                  {"scripts/tool/main.go", nil},
		"a package without any":           {"internal/hub/hub.go", nil},
		"a folder that did not exist":     {"new/one.txt", nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := newRepo(t)
			write(t, dir, "scripts/deploy.sh", "true\n")
			write(t, dir, "scripts/deploy_test.go", nightTag+"\n\npackage scripts\n\nimport _ \"example.com/m/internal/alone\"\n\nconst hook, tool = \"../.hooks/remind.sh\", \"../internal/web\"\n")
			write(t, dir, "pkg/clock/zone/zone_test.go", nightTag+"\n\npackage zone\n")
			commit(t, dir)
			write(t, dir, tc.file, nightTag+"\n\npackage changed\n")
			got, err := nightOf(dir, "main")
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
		})
	}
}
