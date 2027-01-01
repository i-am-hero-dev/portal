package runnercli

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestValidRepoName(t *testing.T) {
	tests := []struct {
		in   string
		want bool
	}{
		{"alice/portal", true},
		{"a/.github", true},
		{"a/..b", true},
		{"a/..", false},
		{"../b", false},
		{"./b", false},
		{"a/.", false},
		{"a", false},
		{"a/b/c", false},
		{"a b/c", false},
		{"", false},
	}
	for _, tt := range tests {
		t.Run(tt.in, func(t *testing.T) { require.Equal(t, tt.want, validRepoName(tt.in)) })
	}
}

func TestCleanGitEnv_DropsRepoSelectingAndConfigVars(t *testing.T) {
	in := []string{
		"PATH=/bin", "GIT_DIR=/x", "GIT_WORK_TREE=/y", "GIT_CONFIG_PARAMETERS='a=b'",
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=a", "GIT_CONFIG_VALUE_0=b", "GIT_SSH_COMMAND=ssh", "HOME=/h",
	}
	require.Equal(t, []string{"PATH=/bin", "GIT_SSH_COMMAND=ssh", "HOME=/h"}, cleanGitEnv(in))
}

// A GIT_DIR in the runner's own environment must not redirect host git.
func TestGit_IgnoresInheritedGitDir(t *testing.T) {
	repo, other := gitRepo(t), gitRepo(t)
	run(t, other, "commit", "-q", "--allow-empty", "-m", "second")
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	got, err := Git(context.Background(), repo, "rev-list", "--count", "HEAD")
	require.NoError(t, err)
	require.Equal(t, "1", got, "the repo in dir, not the one GIT_DIR names")
}

func TestObjectDirs_CheckoutAndBareMirror(t *testing.T) {
	t.Parallel()
	ws := newWorkspace(t, gitRepo(t))
	mirror := filepath.Join(t.TempDir(), "portal.git")
	run(t, t.TempDir(), "init", "-q", "--bare", mirror)
	checkout := gitRepo(t)
	d1, d2 := filepath.Join(t.TempDir(), "a"), filepath.Join(t.TempDir(), "b")
	require.NoError(t, ws.Reg.Put(&Folder{Path: d1, Kind: KindClone, Checkout: checkout}))
	require.NoError(t, ws.Reg.Put(&Folder{Path: d2, Kind: KindClone, Checkout: mirror}))
	got := ws.ObjectDirs(Folders{Repos: []string{d1, d2}})
	require.Equal(t, []string{filepath.Join(checkout, ".git", "objects"), filepath.Join(mirror, "objects")}, got,
		"a checkout keeps objects in .git, a bare mirror directly under its folder")
}

func TestCloneIsOurs(t *testing.T) {
	checkout := filepath.Join(t.TempDir(), "co")
	objs := checkoutObjects(checkout)
	mk := func(t *testing.T, alternates string, gitDir bool) *Folder {
		t.Helper()
		dir := filepath.Join(t.TempDir(), "clone")
		require.NoError(t, os.MkdirAll(dir, 0o700))
		if gitDir {
			info := filepath.Join(dir, ".git", "objects", "info")
			require.NoError(t, os.MkdirAll(info, 0o700))
			if alternates != "" {
				require.NoError(t, os.WriteFile(filepath.Join(info, "alternates"), []byte(alternates), 0o600))
			}
		}
		return &Folder{Path: dir, Kind: KindClone, Checkout: checkout}
	}
	t.Run("normal clone", func(t *testing.T) { require.True(t, cloneIsOurs(mk(t, objs+"\n", true))) })
	t.Run("agent deleted .git: still removable", func(t *testing.T) { require.True(t, cloneIsOurs(mk(t, "", false))) })
	t.Run("alternates point elsewhere", func(t *testing.T) {
		require.False(t, cloneIsOurs(mk(t, objs+"\n/some/other/objects\n", true)))
	})
	t.Run(".git is a symlink", func(t *testing.T) {
		f := mk(t, "", false)
		require.NoError(t, os.Symlink(t.TempDir(), filepath.Join(f.Path, ".git")))
		require.False(t, cloneIsOurs(f))
	})
	t.Run("the clone folder is a symlink", func(t *testing.T) {
		real := mk(t, objs+"\n", true)
		link := filepath.Join(t.TempDir(), "link")
		require.NoError(t, os.Symlink(real.Path, link))
		require.False(t, cloneIsOurs(&Folder{Path: link, Kind: KindClone, Checkout: checkout}))
	})
	t.Run("gone", func(t *testing.T) {
		require.False(t, cloneIsOurs(&Folder{Path: filepath.Join(t.TempDir(), "nope"), Kind: KindClone, Checkout: checkout}))
	})
}

func TestHostPort(t *testing.T) {
	tests := map[string]string{
		"https://gateway.example.com":      "gateway.example.com:443",
		"http://localhost":                "localhost:80",
		"https://gateway.example.com:8443": "gateway.example.com:8443",
		"https://[::1]":                   "[::1]:443",
		"http://[2001:db8::1]":            "[2001:db8::1]:80",
		"https://[::1]:9000":              "[::1]:9000",
	}
	for in, want := range tests {
		require.Equal(t, want, hostPort(in), in)
	}
}

func TestConfig_RetentionFor(t *testing.T) {
	day := 24 * time.Hour
	tests := []struct {
		name string
		days map[string]int
		repo string
		want time.Duration
	}{
		{"nothing set: the default of 7 days", nil, "a/b", DefaultRetention},
		{"the repo's own setting", map[string]int{"a/b": 30}, "a/b", 30 * day},
		{"repo names compare case-insensitively", map[string]int{"A/B": 3}, "a/b", 3 * day},
		{"another repo is not affected", map[string]int{"a/b": 30}, "c/d", DefaultRetention},
		{"the default entry covers the rest", map[string]int{"default": 2}, "c/d", 2 * day},
		{"the repo beats the default entry", map[string]int{"default": 2, "a/b": 14}, "a/b", 14 * day},
		{"zero or negative days are ignored", map[string]int{"a/b": 0, "default": -1}, "a/b", DefaultRetention},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &Config{RetentionDays: tt.days}
			require.Equal(t, tt.want, c.RetentionFor(tt.repo))
		})
	}
	var nilCfg *Config
	require.Equal(t, DefaultRetention, nilCfg.RetentionFor("a/b"))
}

func TestUploadNames_CollidingBaseNamesStayApart(t *testing.T) {
	sep := string(filepath.Separator)
	tests := []struct {
		name  string
		files []string
		want  []string
	}{
		{"no collision", []string{"a.md", "b" + sep + "c.md"}, []string{"a.md", "c.md"}},
		{"same base name in two folders", []string{"a" + sep + "report.md", "b" + sep + "report.md"}, []string{"report.md", "b-report.md"}},
		{"three of a kind", []string{"a" + sep + "r.md", "b" + sep + "r.md", "c" + sep + "r.md"}, []string{"r.md", "b-r.md", "c-r.md"}},
		{"the folder-prefixed name is taken too", []string{"b-r.md", "a" + sep + "r.md", "b" + sep + "r.md"}, []string{"b-r.md", "r.md", "b-r-2.md"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) { require.Equal(t, tt.want, uploadNames(tt.files)) })
	}
}

func TestResultFiles_ThreeFoldersDeep(t *testing.T) {
	dir := t.TempDir()
	for _, rel := range []string{"top.md", "a/one.md", "a/b/two.md", "a/b/c/three.md", "a/b/c/d/four.md"} {
		p := filepath.Join(dir, rel)
		require.NoError(t, os.MkdirAll(filepath.Dir(p), 0o700))
		require.NoError(t, os.WriteFile(p, []byte("x"), 0o600))
	}
	got, err := resultFiles(dir)
	require.NoError(t, err)
	require.Equal(t, []string{"a/b/c/three.md", "a/b/two.md", "a/one.md", "top.md"}, got, "three folders deep is in, four is out")
}
