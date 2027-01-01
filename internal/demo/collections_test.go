package demo

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	// session.Collection("tasks"), s.coll.Database().Collection("feedbackImages")
	collLiteralRe = regexp.MustCompile(`\.Collection\("([A-Za-z_]+)"\)`)
	// const collectionName = "users", eventsCollection = "agent_events"
	collConstRe = regexp.MustCompile(`(?m)^\s*(?:const\s+)?\w*[cC]ollection\w*\s*=\s*"([A-Za-z_]+)"`)
)

// collectionNamesInSource lists every MongoDB collection name the production
// code opens, found by reading the Go source (tests excluded).
func collectionNamesInSource(t *testing.T) []string {
	t.Helper()
	root := filepath.Join("..", "..")
	found := map[string]bool{}
	for _, dir := range []string{"internal", "cmd", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path) //nolint:gosec // reads this repository's own source files in a test
			if err != nil {
				return err
			}
			for _, re := range []*regexp.Regexp{collLiteralRe, collConstRe} {
				for _, m := range re.FindAllStringSubmatch(string(src), -1) {
					found[m[1]] = true
				}
			}
			return nil
		})
		require.NoError(t, err)
	}
	names := make([]string, 0, len(found))
	for n := range found {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

// TestEveryCollectionIsClassified is the guard against forgetting a
// collection (HERO-259). A new collection must be put into wiped (tenant data
// the hourly reset deletes), kept (with the reason) or global (no tenant).
// Otherwise a visitor's data in it would survive the reset.
func TestEveryCollectionIsClassified(t *testing.T) {
	inSource := collectionNamesInSource(t)
	require.Greater(t, len(inSource), 30, "the scan found the app's collections")

	known := map[string]string{}
	for _, n := range wiped {
		known[n] = "wiped"
	}
	for n := range kept {
		assert.NotContains(t, known, n, "%s is in two lists", n)
		known[n] = "kept"
	}
	for n := range global {
		assert.NotContains(t, known, n, "%s is in two lists", n)
		known[n] = "global"
	}
	for _, n := range inSource {
		assert.Contains(t, known, n, "collection %q is opened in the code but is not in wiped, kept or global (internal/demo/collections.go): decide what the hourly demo reset does with it", n)
	}
	// The other direction catches typos and collections that were removed.
	for n := range known {
		assert.Contains(t, inSource, n, "%q is listed in internal/demo/collections.go but no code opens it", n)
	}
	for n := range ownerField {
		assert.Contains(t, wiped, n, "ownerField names a collection that is not wiped")
	}
}
