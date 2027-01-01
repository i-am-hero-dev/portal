package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestAffected_ASlowPackageIsLeftToCI(t *testing.T) {
	const m = "example.com/m/"
	const slow = m + "internal/runnercli"
	for name, tc := range map[string]struct {
		file string
		ci   bool
		runs bool
	}{
		"it only imports what changed":      {"pkg/clock/clock.go", false, false},
		"the same in CI":                    {"pkg/clock/clock.go", true, true},
		"its own code":                      {"internal/runnercli/cli.go", false, true},
		"its own test data":                 {"internal/runnercli/testdata/one.json", false, true},
		"what the runner speaks":            {"internal/runner/proto/proto.go", false, true},
		"a folder that only begins like it": {"internal/runnerlog/log.go", false, false},
		"a file that its tests read":        {"assets/run.sh", false, true},
		"a new go version runs everything":  {"go.mod", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := newRepo(t)
			write(t, dir, "internal/runner/proto/proto.go", "package proto\n")
			write(t, dir, "internal/runnerlog/log.go", "package runnerlog\n")
			write(t, dir, "assets/run.sh", "true\n")
			write(t, dir, "internal/runnercli/cli.go", "package runnercli\n\nimport (\n\t_ \"example.com/m/internal/runner/proto\"\n\t_ \"example.com/m/internal/runnerlog\"\n\t_ \"example.com/m/pkg/clock\"\n)\n")
			write(t, dir, "internal/runnercli/cli_test.go", "package runnercli\n\nconst script = \"../../assets/run.sh\"\n")
			commit(t, dir)
			text := "{}\n"
			switch filepath.Ext(tc.file) {
			case ".go":
				old, err := os.ReadFile(filepath.Join(dir, tc.file)) //nolint:gosec // a file of this test
				require.NoError(t, err)
				text = string(old) + "\nconst W = 2\n"
			case ".mod":
				text = "module example.com/m\n\ngo 1.27\n"
			}
			write(t, dir, tc.file, text)
			got, err := affected(dir, "HEAD", tc.ci)
			require.NoError(t, err)
			if tc.file == "go.mod" {
				assert.Equal(t, []string{everything}, got)
				return
			}
			if tc.runs {
				assert.Contains(t, got, slow)
			} else {
				assert.NotContains(t, got, slow)
				assert.NotEmpty(t, got, "the others run")
			}
		})
	}
}

func TestAffected_ASlowPackageWithANewVersionOfAModule(t *testing.T) {
	const slow = "example.com/m/internal/runnercli"
	dir, goMod := newRepoWithModules(t)
	write(t, dir, "internal/runnercli/cli.go", "package runnercli\n\nimport _ \"example.com/one/two\"\n")
	commit(t, dir)
	for module, runs := range map[string]bool{"example.com/one/two": true, "example.com/one": false} {
		write(t, dir, "go.mod", strings.Replace(goMod, "\t"+module+" v1.0.0", "\t"+module+" v1.1.0", 1))
		got, err := affected(dir, "HEAD", false)
		require.NoError(t, err)
		assert.NotEmpty(t, got, module)
		assert.Equal(t, runs, slices.Contains(got, slow), module)
	}
}

// A name in the list that is no folder any more would leave nothing out.
func TestLeftToCI_TheFoldersExist(t *testing.T) {
	for p, folders := range leftToCI {
		assert.Contains(t, folders, p, "a change of its own runs it")
		for _, d := range append(folders, p) {
			assert.DirExists(t, filepath.Join("..", "..", d))
		}
	}
}
