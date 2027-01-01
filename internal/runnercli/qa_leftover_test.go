package runnercli

import (
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The parts of the walks on real Docker (qa_docker_night_test.go) that need no Docker.

// outputWords are the words of the command's stdout. Docker prints its warnings on stderr, and
// none of them is a name.
func outputWords(cmd *exec.Cmd) ([]string, error) {
	out, err := cmd.Output()
	return strings.Fields(string(out)), err
}

// survivors are the recorded volumes that are still listed.
func survivors(recorded, listed []string) []string {
	return slices.DeleteFunc(slices.Clone(recorded), func(v string) bool { return !slices.Contains(listed, v) })
}

func TestSurvivors_NamesTheVolumeThatIsLeft(t *testing.T) {
	recorded := []string{"demo-qa_kept", "0a1b2c"}

	assert.Equal(t, []string{"0a1b2c"}, survivors(recorded, []string{"another", "0a1b2c"}))
	assert.Empty(t, survivors(recorded, []string{"another"}))
	assert.Equal(t, []string{"demo-qa_kept", "0a1b2c"}, recorded, "the record is not changed")
}

func TestOutputWords_LeavesStderrOut(t *testing.T) {
	got, err := outputWords(exec.Command("sh", "-c", "echo 'demo-qa_kept 0a1b2c '; echo 'WARNING: a plugin is old' >&2"))

	require.NoError(t, err)
	assert.Equal(t, []string{"demo-qa_kept", "0a1b2c"}, got)
}
