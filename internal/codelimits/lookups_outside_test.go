package codelimits

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The source is a link to a second link outside the checkout: neither it nor what it names is
// looked up, by the check of the tree or by the copy of it.
func TestLookups_NoneOutsideForALinkedSource(t *testing.T) {
	outside := t.TempDir()
	put(t, outside, "secret.go", "package a\n")
	require.NoError(t, os.Symlink("secret.go", filepath.Join(outside, "second")))
	root := repo(t, map[string]string{"go.mod": "module acme.test/a\n\ngo 1.26\n"})
	rel, err := filepath.Rel(root, filepath.Join(outside, "second"))
	require.NoError(t, err)
	require.NoError(t, os.Symlink(rel, filepath.Join(root, "a.go")))
	seen := looked(t)

	_, err = Lines(root)
	require.ErrorContains(t, err, "a.go is a link out of the tree")
	_, drop, err := Freeze(root)
	if err == nil {
		drop()
	}

	assert.Contains(t, *seen, filepath.Join(root, "a.go"), "a lookup inside the tree is recorded")
	assert.Empty(t, underDir(*seen, outside))
}
