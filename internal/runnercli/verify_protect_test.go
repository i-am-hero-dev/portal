package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An agent that loosens .golangci.yml in its run folder gets a red verify
// naming the file; once it reverts, the same plan is green.
func TestVerifier_ProtectedConfigMustMatchDefaultBranch(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, ".golangci.yml"), []byte("linters: strict\n"), 0o600))
	run(t, checkout, "add", ".golangci.yml")
	run(t, checkout, "commit", "-q", "-m", "lint config")
	folder := filepath.Join(t.TempDir(), "run")
	run(t, filepath.Dir(folder), "clone", "-q", checkout, folder)

	v := &verifier{exec: func(context.Context, *VerifyPlan, string) (string, int, error) { return "", 0, nil }}
	plan := &VerifyPlan{
		Folder: folder, Checkout: checkout, Where: WhereHost, Commands: []string{"check"},
		Protect: []string{".golangci.yml", "absent.yml"},
	}

	res, err := v.run(context.Background(), plan)
	require.NoError(t, err)
	assert.True(t, res.Pass, "untouched protected files keep verify green")

	require.NoError(t, os.WriteFile(filepath.Join(folder, ".golangci.yml"), []byte("linters: none\n"), 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(folder, "absent.yml"), []byte("x\n"), 0o600))
	res, err = v.run(context.Background(), plan)
	require.NoError(t, err)
	assert.False(t, res.Pass)
	assert.Equal(t, 2, res.Errors)
	assert.Contains(t, res.Report, ".golangci.yml, absent.yml")
}

func TestValidProtectPath(t *testing.T) {
	for p, ok := range map[string]bool{
		".golangci.yml": true, "build/tags.mk": true, "../x": false, "/etc/passwd": false, "-x": false, "a/../b": false,
	} {
		assert.Equal(t, ok, validProtectPath(p), p)
	}
}

// HERO-286 review: a protected path turned into a link (to any host file)
// is a change, never followed.
func TestVerifier_ProtectedLinkIsAChange(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, ".golangci.yml"), []byte("linters: strict\n"), 0o600))
	run(t, checkout, "add", ".golangci.yml")
	run(t, checkout, "commit", "-q", "-m", "lint config")
	folder := filepath.Join(t.TempDir(), "run")
	run(t, filepath.Dir(folder), "clone", "-q", checkout, folder)
	target := filepath.Join(checkout, ".golangci.yml") // same bytes, but a link
	require.NoError(t, os.Remove(filepath.Join(folder, ".golangci.yml")))
	require.NoError(t, os.Symlink(target, filepath.Join(folder, ".golangci.yml")))

	changed, err := changedProtected(context.Background(), &VerifyPlan{Folder: folder, Checkout: checkout, Protect: []string{".golangci.yml"}})
	require.NoError(t, err)
	assert.Equal(t, []string{".golangci.yml"}, changed)
}

// HERO-285 review: generate runs before the protected check, so code in
// generate that rewrites a protected file makes verify red, and the
// runner's commit never takes the protected file.
func TestVerifier_ProtectedCheckedAfterGenerate(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	require.NoError(t, os.WriteFile(filepath.Join(checkout, ".golangci.yml"), []byte("linters: strict\n"), 0o600))
	run(t, checkout, "add", ".golangci.yml")
	run(t, checkout, "commit", "-q", "-m", "lint config")
	folder := filepath.Join(t.TempDir(), "run")
	run(t, filepath.Dir(folder), "clone", "-q", checkout, folder)
	run(t, folder, "config", "user.email", "t@example.com")
	run(t, folder, "config", "user.name", "t")
	// The agent staged a file of its own before verify.
	require.NoError(t, os.WriteFile(filepath.Join(folder, "staged.go"), []byte("package x\n"), 0o600))
	run(t, folder, "add", "staged.go")

	v := &verifier{exec: func(_ context.Context, p *VerifyPlan, c string) (string, int, error) {
		if c == "gen" {
			_ = os.WriteFile(filepath.Join(p.Folder, ".golangci.yml"), []byte("linters: none\n"), 0o600)    //nolint:gosec // test folder
			return "", 0, os.WriteFile(filepath.Join(p.Folder, "x_templ.go"), []byte("package x\n"), 0o600) //nolint:gosec // test folder
		}
		return "", 0, nil
	}}
	res, err := v.run(context.Background(), &VerifyPlan{
		Folder: folder, Checkout: checkout, Where: WhereHost,
		Generate: []string{"gen"}, Commands: []string{"check"}, Protect: []string{".golangci.yml"},
	})
	require.NoError(t, err)
	assert.False(t, res.Pass)
	assert.Contains(t, res.Report, ".golangci.yml")
	files, err := Git(context.Background(), folder, "show", "--name-only", "--format=", "HEAD")
	require.NoError(t, err)
	assert.Equal(t, "x_templ.go", files, "only the generated file: not the protected one, not the agent's staged one")
}

func TestParseStatusZ_Rename(t *testing.T) {
	st := parseStatusZ("R  new.go\x00old.go\x00 M a.go\x00?? b.go\x00")
	assert.Equal(t, map[string]string{"new.go": "R ", "a.go": " M", "b.go": "??"}, st)
}

// HERO-344: a protected file under a folder that is a link to the host is a
// change, even when the bytes behind the link match the default branch.
func TestVerifier_ProtectedParentLinkIsAChange(t *testing.T) {
	t.Parallel()
	checkout := gitRepo(t)
	require.NoError(t, os.MkdirAll(filepath.Join(checkout, "config"), 0o750))
	require.NoError(t, os.WriteFile(filepath.Join(checkout, "config", "lint.yaml"), []byte("strict\n"), 0o600))
	run(t, checkout, "add", "config")
	run(t, checkout, "commit", "-q", "-m", "lint config")
	folder := filepath.Join(t.TempDir(), "run")
	run(t, filepath.Dir(folder), "clone", "-q", checkout, folder)
	require.NoError(t, os.RemoveAll(filepath.Join(folder, "config")))
	require.NoError(t, os.Symlink(filepath.Join(checkout, "config"), filepath.Join(folder, "config")))

	changed, err := changedProtected(context.Background(), &VerifyPlan{Folder: folder, Checkout: checkout, Protect: []string{"config/lint.yaml"}})
	require.NoError(t, err)
	assert.Equal(t, []string{"config/lint.yaml"}, changed)
}
