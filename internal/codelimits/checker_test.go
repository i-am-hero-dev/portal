package codelimits

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestChecker_ExitCodes(t *testing.T) {
	bin, root := checker(t, false), repo(t, map[string]string{})
	code, out, errs := ran(t, bin, root, "main")
	require.Equal(t, 0, code, errs)
	assert.Empty(t, out)

	put(t, root, "a.go", tooLong())
	code, out, errs = ran(t, bin, root, "main")
	require.Equal(t, 1, code, errs)
	assert.True(t, strings.HasPrefix(out, "rule: a.go has 256 lines"), out)

	code, out, errs = ran(t, bin, root, "0000000000000000000000000000000000000000")
	require.Equal(t, 2, code, errs)
	assert.Empty(t, out)

	code, out, errs = ran(t, bin, root) // no origin/main and no argument
	require.Equal(t, 1, code, errs)
	assert.Contains(t, out, "rule: a.go")
	assert.Contains(t, errs, "NOT checked")
}

func TestChecker_OneFindingOneLine(t *testing.T) {
	root := repo(t, map[string]string{})
	put(t, root, "a\nrule: b.go", tooLong())
	code, out, errs := ran(t, checker(t, false), root, "main")
	require.Equal(t, 1, code, errs)
	assert.Equal(t, 1, strings.Count(out, "\n"), out)
	assert.True(t, strings.HasPrefix(out, `rule: a\nrule: b.go has`), out)
}

func TestChecker_ALinkOutOfTheTree(t *testing.T) {
	outside := t.TempDir()
	put(t, outside, "secret.go", "package a // see SECRET-1\n")
	put(t, outside, "SKILL.md", "SECRET-1\n")
	for name, c := range map[string]struct{ link, to string }{
		"a Go file":      {"a.go", filepath.Join(outside, "secret.go")},
		"a list":         {longFile, filepath.Join(outside, "secret.go")},
		"a skill folder": {filepath.Dir(skillFile), outside},
		"a script":       {"a.js", filepath.Join(outside, "secret.go")},
		"a folder of it": {"static", outside},
		"into .git":      {"b.go", ".git/config"},
	} {
		root := repo(t, map[string]string{"static/secret.go": "package a\n"})
		require.NoError(t, os.MkdirAll(filepath.Join(root, filepath.Dir(c.link)), 0o750))
		if name == "a folder of it" { // a tracked file whose folder became a link
			require.NoError(t, os.RemoveAll(filepath.Join(root, c.link)))
		}
		require.NoError(t, os.Symlink(c.to, filepath.Join(root, c.link)))
		code, out, errs := ran(t, checker(t, false), root, "main")
		require.Equal(t, 2, code, "%s: %s%s", name, out, errs)
		assert.Empty(t, out, name)
		assert.Contains(t, errs, filepath.ToSlash(c.link), name)
		assert.NotContains(t, errs, "SECRET-1", name)
	}
}
