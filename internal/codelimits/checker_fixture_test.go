package codelimits

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

var builds, built sync.Map

// TestMain removes the binaries that the tests built.
func TestMain(m *testing.M) {
	code := m.Run()
	built.Range(func(dir, _ any) bool {
		_ = os.RemoveAll(dir.(string)) //nolint:errcheck // a temporary folder
		return true
	})
	os.Exit(code)
}

// checker is the binary that make rules-checker builds, or with full the one go run makes.
func checker(t *testing.T, full bool) string {
	t.Helper()
	once, _ := builds.LoadOrStore(full, sync.OnceValues(func() (string, error) {
		dir, err := os.MkdirTemp("", "checker")
		if err != nil {
			return "", err
		}
		built.Store(dir, true)
		out := filepath.Join(dir, "check")
		cmd := exec.Command("make", "rules-checker", "OUT="+out)
		if full {
			cmd = exec.Command("go", "build", "-o", out, "./internal/codelimits/check")
		}
		cmd.Dir = "../.."
		said, err := cmd.CombinedOutput()
		if err != nil {
			return "", errors.New(string(said))
		}
		return out, nil
	}))
	path, err := once.(func() (string, error))()
	require.NoError(t, err)
	return path
}

// ran runs a checker in a tree and returns its exit code and what it wrote.
func ran(t *testing.T, bin, root string, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(bin, args...) //nolint:gosec // the checker that the test built
	var out, errs bytes.Buffer
	cmd.Dir, cmd.Stdout, cmd.Stderr = root, &out, &errs
	var exit *exec.ExitError
	if err := cmd.Run(); errors.As(err, &exit) {
		code = exit.ExitCode()
	} else {
		require.NoError(t, err)
	}
	return code, out.String(), errs.String()
}

// tooLong is a Go file over the limit.
func tooLong() string { return "package a\n" + strings.Repeat("\n", maxLines) }
