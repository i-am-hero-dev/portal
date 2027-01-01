package main

import (
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestEnvironment_LimitsTheTestsInsideAPackage(t *testing.T) {
	for name, tc := range map[string]struct {
		env   []string
		cores int
		want  string
	}{
		"a quarter of the cores":       {nil, 14, "3"},
		"a small machine":              {nil, 2, "1"},
		"the caller's stays":           {[]string{"GOMAXPROCS=8"}, 14, "8"},
		"an empty one is none":         {[]string{"GOMAXPROCS="}, 14, "3"},
		"the last of two counts":       {[]string{"GOMAXPROCS=8", "GOMAXPROCS="}, 14, "3"},
		"a longer name is another one": {[]string{"GOMAXPROCS_X=8", "MY_GOMAXPROCS=8"}, 14, "3"},
	} {
		got := ""
		for _, e := range environment(tc.env, "", tc.cores) {
			if v, ok := strings.CutPrefix(e, "GOMAXPROCS="); ok {
				got = v // the last one counts for a program too
			}
		}
		assert.Equal(t, tc.want, got, name)
	}
}

// The caller's environment is not written to.
func TestEnvironment_LeavesTheCallersAlone(t *testing.T) {
	env := make([]string, 1, 8)
	env[0] = "A=1"
	environment(env, "", 14)
	assert.Equal(t, make([]string, 7), env[1:8])
}

// What a command gets from the program itself.
func TestRun_LimitsTheTestsInsideAPackage(t *testing.T) {
	bin := build(t)
	quarter, err := number("", runtime.NumCPU())
	require.NoError(t, err)
	for name, tc := range map[string]struct {
		set  []string
		want string
	}{
		"nothing set": {nil, strconv.Itoa(quarter)},
		"set by hand": {[]string{"GOMAXPROCS=5"}, "5"},
		"in CI":       {[]string{"CI=1"}, ""},
	} {
		cmd := exec.CommandContext(t.Context(), bin, "sh", "-c", `echo "$GOMAXPROCS"`)
		cmd.Env = append(without(os.Environ(), "GOMAXPROCS"), "CI=", held+"=", "GOCACHE="+t.TempDir())
		cmd.Env = append(cmd.Env, tc.set...)
		out, err := cmd.Output()
		require.NoError(t, err, name)
		assert.Equal(t, tc.want+"\n", string(out), name)
	}
}

func without(env []string, name string) []string {
	return slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, name+"=") })
}
