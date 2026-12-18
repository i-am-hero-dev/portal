package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

// A container verify of a Go repo first fetches its modules on the host,
// so the read-only cache the container sees has them; nothing is said
// when it works, and a repo without go.mod is left alone.
func TestFillModCache_FetchesOnlyForGoRepos(t *testing.T) {
	if goModCache(context.Background()) == "" {
		t.Skip("no Go on this host")
	}
	var said strings.Builder
	v := &verifier{ModCache: t.TempDir(), Out: func(s string) { said.WriteString(s) }}
	dir := t.TempDir()
	v.fillModCache(context.Background(), &VerifyPlan{Folder: dir, Where: WhereContainer})
	require.Empty(t, said.String(), "no go.mod: nothing to fetch")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.21\n"), 0o600))
	v.fillModCache(context.Background(), &VerifyPlan{Folder: dir, Where: WhereContainer})
	require.Empty(t, said.String(), "a module with no requirements downloads fine")

	require.NoError(t, os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module x\n\ngo 1.21\n\nrequire example.invalid/nope v1.0.0\n"), 0o600))
	t.Setenv("GOPROXY", "off")
	v.fillModCache(context.Background(), &VerifyPlan{Folder: dir, Where: WhereContainer})
	require.Contains(t, said.String(), "go mod download on the host failed", "a failure is said in the verify log")
}
