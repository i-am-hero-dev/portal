package testfiles

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const root = "../.."

// runsPrograms are the imports of a package that runs installed programs, or tests one that does.
var runsPrograms = []string{`"os/exec"`, `/internal/runnercli"`, `/internal/hookcli"`}

// noPrograms import os/exec and are right not to read the variable.
var noPrograms = map[string]string{
	"pkg/dockertool":   "runs only its own test binary; Docker is in TEST_DOCKER",
	"pkg/temporaltest": "records histories only when it is asked to, then without the cache",
	"pkg/testfiles":    "this test, of a script that it reads",
}

// goFiles calls look for each file of Go code that somebody wrote here.
func goFiles(t *testing.T, look func(path string, body []byte)) {
	t.Helper()
	for _, top := range []string{"cmd", "internal", "pkg", "plugin", "scripts"} {
		err := filepath.WalkDir(filepath.Join(root, top), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_templ.go") || strings.Contains(path, "/testdata/") {
				return err
			}
			body, err := os.ReadFile(path) //nolint:gosec // files of this repository
			if err == nil {
				look(path, body)
			}
			return err
		})
		if !os.IsNotExist(err) { // the public repository has no plugin
			require.NoError(t, err)
		}
	}
}

// A package whose tests run git, node or another program must say so, or Go goes on
// reporting a result from before the program was replaced.
func TestPrograms_EveryPackageThatRunsOneReadsThem(t *testing.T) {
	type pkg struct{ tests, runs, reads bool }
	all := map[string]*pkg{}
	goFiles(t, func(path string, body []byte) {
		dir, err := filepath.Rel(root, filepath.Dir(path))
		require.NoError(t, err)
		p := all[dir]
		if p == nil {
			p = &pkg{}
			all[dir] = p
		}
		p.tests = p.tests || strings.HasSuffix(path, "_test.go")
		p.reads = p.reads || bytes.Contains(body, []byte("testfiles.Programs(t)"))
		for _, name := range runsPrograms {
			p.runs = p.runs || bytes.Contains(body, []byte(name))
		}
	})
	require.True(t, all["internal/runnercli"].reads, "the search finds something")
	for dir, p := range all {
		if p.tests && p.runs && noPrograms[dir] == "" && !p.reads {
			t.Errorf("%s runs programs: add a test there that calls testfiles.Programs(t)", dir)
		}
	}
}

// The line changes when a program is replaced by another one at the same path.
func TestProgramsScript(t *testing.T) {
	script, err := filepath.Abs(filepath.Join(root, "scripts", "test-programs.sh"))
	require.NoError(t, err)
	Reads(t, script)
	Programs(t)
	dir := t.TempDir()
	line := func(git string) string {
		require.NoError(t, os.WriteFile(filepath.Join(dir, "git"), []byte("#!/bin/sh\necho git version 1\n"+git), 0o700)) //nolint:gosec // a program
		cmd := exec.CommandContext(t.Context(), script)                                                                   //nolint:gosec // a script of this repository
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
		out, err := cmd.Output()
		require.NoError(t, err)
		return string(out)
	}
	first := line("")
	require.Contains(t, first, "git version 1")
	require.Contains(t, first, " bash=")
	require.Contains(t, first, " sleep=")
	require.Equal(t, 1, strings.Count(first, "\n"), "it is one variable: %s", first)
	require.Equal(t, first, line(""))
	require.NotEqual(t, first, line("# replaced\n"))
	before := line("")
	require.NoError(t, os.WriteFile(filepath.Join(dir, "sleep"), []byte("#!/bin/sh\n"), 0o700)) //nolint:gosec // a program
	require.NotEqual(t, before, line(""), "sleep is another one now")
}

// started finds the program in a call that names it.
var started = regexp.MustCompile(`exec\.(?:Command\(|LookPath\(|CommandContext\([^",]+, )"([^"]+)"`)

// notWatched are programs that no test starts for real, and scripts of this repository.
var notWatched = map[string]string{
	"caffeinate":           "the tests have an answer of their own for it",
	"claude":               "only when a person asks for it with a variable",
	"container":            "the tests have an answer of their own for it",
	"gh":                   "the same",
	"hc":                   "the same",
	"herdr-app":            "the same",
	"pmset":                "the tests have an answer of their own for it",
	"temporal":             "only when a person records histories, never from the cache",
	"with-test-servers.sh": "a script here",
}

// A program that is not in the list of the script can be replaced and nobody notices.
func TestProgramsScript_HasEveryProgramThatIsStarted(t *testing.T) {
	Reads(t, filepath.Join(root, "scripts", "test-programs.sh"))
	script, err := os.ReadFile(filepath.Join(root, "scripts", "test-programs.sh"))
	require.NoError(t, err)
	_, list, found := strings.Cut(string(script), "names=(")
	require.True(t, found)
	list, _, _ = strings.Cut(list, ")")
	names := map[string]bool{}
	for _, name := range strings.Fields(list) {
		names[name] = true
	}
	seen := 0
	goFiles(t, func(path string, body []byte) {
		for _, m := range started.FindAllSubmatch(body, -1) {
			name := filepath.Base(string(m[1]))
			seen++
			if !names[name] && notWatched[name] == "" {
				t.Errorf("%s starts %s: add it to scripts/test-programs.sh", path, name)
			}
		}
	})
	require.Greater(t, seen, 20, "the search finds something")
}
