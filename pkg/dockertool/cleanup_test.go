package dockertool

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// The shared MongoDB of a package runs until its TestMain stops it. A package
// without one left a server behind at every run.
func TestSharedMongo_EveryPackageStopsIt(t *testing.T) {
	t.Parallel()
	uses := regexp.MustCompile(`dockermongo\.(SharedSession|SharedURI|OwnDatabase|DatabaseWith|PackageDatabase)\(`)
	stops := regexp.MustCompile(`dockermongo\.(Main|StopShared)\(`)
	used, stopped := map[string]string{}, map[string]bool{}
	for _, dir := range []string{"internal", "pkg", "cmd"} {
		require.NoError(t, filepath.WalkDir(filepath.Join("..", "..", dir), func(path string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			code, err := os.ReadFile(path) //nolint:gosec // a file of this repository
			if err != nil {
				return err
			}
			if uses.Match(code) {
				used[filepath.Dir(path)] = path
			}
			if stops.Match(code) {
				stopped[filepath.Dir(path)] = true
			}
			return nil
		}))
	}
	require.NotEmpty(t, used)
	for dir, path := range used {
		if !stopped[dir] {
			t.Errorf("%s: add func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) } to the package, or its MongoDB stays", path)
		}
	}
}
