package codelimits

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// once runs do the first time that name is about to be opened.
func once(t *testing.T, name string, do func()) {
	t.Helper()
	done := false
	opening = func(part string) {
		if filepath.Base(part) == name && !done {
			done = true
			do()
		}
	}
	t.Cleanup(func() {
		opening = func(string) {}
		assert.True(t, done, "nothing opened "+name)
	})
}

// A .git that becomes a link after it was judged is not followed.
func TestFreeze_ASwappedGitFolder(t *testing.T) {
	other := repo(t, map[string]string{})
	run(t, other, "branch", "private")
	root := repo(t, map[string]string{})
	run(t, root, "pack-refs", "--all")
	once(t, "packed-refs", func() {
		require.NoError(t, os.Rename(filepath.Join(root, ".git"), filepath.Join(root, "was")))
		link(t, filepath.Join(other, ".git"), filepath.Join(root, ".git"))
	})

	dir, drop, err := Freeze(root)
	if err != nil {
		return // refused is as good
	}
	t.Cleanup(drop)

	_, err = git(dir, "rev-parse", "--verify", "private")
	require.Error(t, err)
}

// Git goes on working in the clone while it is copied: the copy stays whole.
func TestFreeze_GitWorksMeanwhile(t *testing.T) {
	type work struct {
		at string
		do []string
	}
	cases := map[string]work{
		"a commit":            {"HEAD", []string{"commit", "-q", "--allow-empty", "-m", "more"}},
		"a gc at the objects": {"objects", []string{"gc", "-q", "--prune=now"}},
		"refs are packed":     {"packed-refs", []string{"pack-refs", "--all"}},
		"a new branch":        {"HEAD", []string{"switch", "-q", "-c", "fresh"}},
		"the index is split":  {"index", []string{"update-index", "--split-index"}},
	}
	if runtime.GOOS == "linux" { // other disks take no such name
		cases["a new branch that is no UTF-8"] = work{"HEAD", []string{"switch", "-q", "-c", "fresh\xff"}}
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			root := repo(t, map[string]string{"f.js": "x\n"})
			put(t, root, "f.js", "yy\n")
			once(t, c.at, func() { run(t, root, c.do...) })

			dir, drop, err := Freeze(root)
			require.NoError(t, err)
			t.Cleanup(drop)

			d, err := readDiff(dir, "main")
			require.NoError(t, err)
			require.Len(t, d.files, 1)
		})
	}
}

// The packs that git maintenance writes have names of their own.
func TestFreeze_PacksOfMaintenance(t *testing.T) {
	root := repo(t, map[string]string{"f.js": "x\n"})
	put(t, root, "f.js", "yy\n")
	for range 2 {
		run(t, root, "maintenance", "run", "--task=loose-objects")
	}
	packs, err := filepath.Glob(filepath.Join(root, ".git", "objects", "pack", "loose-*.pack"))
	require.NoError(t, err)
	require.NotEmpty(t, packs)

	dir, drop, err := Freeze(root)
	require.NoError(t, err)
	t.Cleanup(drop)

	d, err := readDiff(dir, "main")
	require.NoError(t, err)
	require.Len(t, d.files, 1)
}

// A branch name is bytes: only a part that leads elsewhere makes it one that is not copied.
func TestRefName(t *testing.T) {
	for name, want := range map[string]bool{
		"refs/heads/main": true, "refs/heads/fresh\xff": true, "refs/heads/a b": true,
		"refs/heads/../../config": false, "refs/./x": false, "refs//x": false, "refs/heads/": false,
		"config": false, "/refs/heads/x": false,
	} {
		assert.Equal(t, want, refName(name), "%q", name)
	}
}
