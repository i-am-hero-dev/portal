package wire_test

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Only the waiter may read a tier file from GitHub: the hub answers requests,
// and a request never waits for an outside service.
func TestTierFileReader_IsBuiltOnlyInTheWaiter(t *testing.T) {
	root := filepath.Join("..", "..", "..")
	reader := regexp.MustCompile(`\bReadTierFile\(|\bTierFiles\{|\bNewRefresher\(`)
	allowed := []string{
		"cmd/waiter/",
		"internal/github/",                          // the reader itself
		"internal/tasktier/iface.go",                // its interface
		"internal/tasktier/service/refresh_repo.go", // what uses it
		"internal/tasktier/wire/wire.go",            // builds that for the waiter
	}
	found := 0
	for _, dir := range []string{"cmd", "internal", "pkg"} {
		require.NoError(t, filepath.WalkDir(filepath.Join(root, dir), func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			src, err := os.ReadFile(path) //nolint:gosec // a path of this repo
			if err != nil {
				return err
			}
			if !reader.Match(src) {
				return nil
			}
			found++
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			for _, a := range allowed {
				if strings.HasPrefix(filepath.ToSlash(rel), a) {
					return nil
				}
			}
			assert.Fail(t, "a tier file reader outside the waiter", rel)
			return nil
		}))
	}
	assert.GreaterOrEqual(t, found, len(allowed), "the names in this test are still the ones in the code")
}
