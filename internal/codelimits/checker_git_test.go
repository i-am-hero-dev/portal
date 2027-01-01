package codelimits

import (
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A filter of the clone's own settings runs on the files that the tree picks.
func TestChecker_AFilterOfTheCloneRunsNothing(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "ran")
	root := repo(t, map[string]string{"f.js": "x\n"})
	put(t, root, "c.sh", "touch '"+marker+"'\ncat\n")
	put(t, root, ".gitattributes", "*.js filter=f\n")
	run(t, root, "config", "filter.f.clean", "sh ./c.sh")
	put(t, root, "f.js", "yy\n")
	code, out, errs := ran(t, checker(t, false), root, "main")
	require.Equal(t, 0, code, out+errs)
	assert.NoFileExists(t, marker)
}

// The built binary still asks for the skill beside a changed tool list.
func TestChecker_TheSkillBesideATool(t *testing.T) {
	root := repo(t, map[string]string{payTool: "old\n", skillFile: "skill\n"})
	put(t, root, payTool, "new\n")
	code, out, errs := ran(t, checker(t, false), root, "main")
	require.Equal(t, 1, code, errs)
	assert.Contains(t, out, "rule: what agents see of pay changed")
}

// A folder of the base that became a file is a change like any other.
func TestChecker_AFolderThatBecameAFile(t *testing.T) {
	root := repo(t, map[string]string{"d/a.js": "x\n"})
	run(t, root, "rm", "-rq", "d")
	put(t, root, "d", "y\n")
	code, out, errs := ran(t, checker(t, false), root, "main")
	require.Equal(t, 0, code, out+errs)
}
