package main

import (
	"crypto/sha1" //nolint:gosec // the name git gives an object
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A real history: B after A, and C after B dated a day before it. Ancestry decides, not
// the date, and a tag named like a short id does not stand in for the commit.
func TestGitDescends(t *testing.T) {
	dir := t.TempDir()
	run := func(date string, args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(cmd.Environ(), "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date,
			"GIT_AUTHOR_NAME=alice", "GIT_AUTHOR_EMAIL=alice@example.com", "GIT_COMMITTER_NAME=alice", "GIT_COMMITTER_EMAIL=alice@example.com")
		out, err := cmd.CombinedOutput()
		require.NoError(t, err, string(out))
		return strings.TrimSpace(string(out))
	}
	run("", "init", "-q")
	commit := func(date string) string {
		run(date, "commit", "-q", "--allow-empty", "-m", "x")
		return run(date, "rev-parse", "HEAD")[:9]
	}
	a := commit("2026-12-10T10:00:00Z")
	b := commit("2026-12-12T10:00:00Z")
	c := commit("2026-12-11T10:00:00Z") // dated before its parent
	descends := gitDescends(t.Context(), dir)
	assert.True(t, descends(c, b), "a child dated before its parent")
	assert.False(t, descends(b, c))
	assert.True(t, descends(b, a))
	assert.False(t, descends(b, b))
	assert.False(t, descends(b, "abcdef0123"), "a commit the clone does not have")
	assert.False(t, descends(b, "--all"), "no commit id")
	run("", "tag", c, a) // a tag named like the short id of C, on A
	assert.False(t, descends(b, c), "the tag does not stand in for C")
	assert.True(t, descends(c, b))
	full := run("", "rev-parse", "HEAD")
	assert.True(t, descends(full, b), "a full id")
	assert.False(t, descends(b, strings.Repeat("ab", 20)), "a full id that the clone does not have")

	m, err := newManifest(t.Context(), dir, c, "2026-12-11T10:00:00Z")
	require.NoError(t, err)
	assert.Equal(t, full, m.Commit, "a release has the full id of its commit")
	assert.Equal(t, full, commitOf(t.Context(), dir, c), "the commit, not the tag of that name")
	assert.Empty(t, commitOf(t.Context(), dir, "abcdef0123"), "not in the clone")
	assert.Empty(t, commitOf(t.Context(), dir, twoCommits(t, dir)), "two commits begin so")
}

// Of two commits that begin alike git cannot read one: the other is not the only one.
func TestFullCommit_AnObjectThatCannotBeRead(t *testing.T) {
	dir := t.TempDir()
	run := func(args ...string) string {
		t.Helper()
		out, err := git(t.Context(), dir, args...).Output()
		require.NoError(t, err)
		return string(out)
	}
	run("init", "-q")
	short := twoCommits(t, dir)
	both := strings.Fields(run("rev-parse", "--disambiguate="+short))
	require.Len(t, both, 2)
	broken := filepath.Join(dir, ".git", "objects", both[1][:2], both[1][2:])
	require.NoError(t, os.Chmod(broken, 0o600))
	require.NoError(t, os.WriteFile(broken, []byte("no object"), 0o600))
	require.Len(t, strings.Fields(run("rev-parse", "--disambiguate="+short)), 2, "git still names both")

	_, err := fullCommit(t.Context(), dir, short)
	require.ErrorContains(t, err, both[1], "which object it was")
	assert.Empty(t, commitOf(t.Context(), dir, short))
}

// twoCommits stores two commits whose ids begin with the seven digits it returns.
func twoCommits(t *testing.T, dir string) string {
	t.Helper()
	seen := map[string]string{}
	for i := range 1 << 20 {
		b := fmt.Sprintf("tree 4b825dc642cb6eb9a060e54bf8d69288fbee4904\nauthor alice <alice@example.com> %d +0000\ncommitter alice <alice@example.com> %d +0000\n\nx\n", i, i)
		sum := fmt.Sprintf("%x", sha1.Sum(fmt.Appendf(nil, "commit %d\x00%s", len(b), b))) //nolint:gosec // the name git gives an object
		other, ok := seen[sum[:7]]
		if !ok {
			seen[sum[:7]] = b
			continue
		}
		for _, one := range []string{other, b} {
			cmd := exec.Command("git", "hash-object", "-t", "commit", "-w", "--literally", "--stdin")
			cmd.Dir, cmd.Stdin = dir, strings.NewReader(one)
			out, err := cmd.CombinedOutput()
			require.NoError(t, err, string(out))
		}
		return sum[:7]
	}
	t.Fatal("no two commits begin alike")
	return ""
}
