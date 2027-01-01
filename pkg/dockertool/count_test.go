package dockertool

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

// The run counts a database once, however often its test opens it, and the count of a wait
// passes over it.
func TestUsesDatabase_OnceForEachName(t *testing.T) {
	was := noteDir
	t.Cleanup(func() { noteDir = was })
	noteDir = t.TempDir()
	one, two := noteDir+"/one", noteDir+"/two" // no names of an earlier run of this test
	Counted(t, "mongo", func() {
		for _, name := range []string{one, one, two} {
			UsesDatabase(name)
		}
	})
	raw, err := os.ReadFile(noteFile())
	require.NoError(t, err)
	require.Equal(t, "database pkg/dockertool\ndatabase pkg/dockertool\n", string(raw))
}
