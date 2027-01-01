package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func text(lines string) string { return strings.Join(strings.Split(lines, ""), "\n") + "\n" }

func TestCleanMerge_AsGitSays(t *testing.T) {
	t.Parallel()
	const base = "abcdefghijklmnopqrst"
	for name, tc := range map[string]struct {
		ours, theirs map[string]string
		// merged is written into the merge before its commit, nil = as git left it.
		merged map[string]string
		// strategy of git merge; a conflict is resolved by merged.
		strategy string
		clean    bool
	}{
		"different files":         {ours: map[string]string{"one": text("Abc")}, theirs: map[string]string{"new": text("n")}, clean: true},
		"different places":        {ours: map[string]string{"both": text("XYab" + base[3:])}, theirs: map[string]string{"both": text(base[:15] + "Qqrst")}, clean: true},
		"the same change":         {ours: map[string]string{"both": text("X" + base)}, theirs: map[string]string{"both": text("X" + base + "Z")}, clean: true},
		"both removed it":         {ours: map[string]string{"both": "", "one": text("A")}, theirs: map[string]string{"both": ""}, clean: true},
		"no newline at the end":   {ours: map[string]string{"both": text("X" + base)}, theirs: map[string]string{"both": strings.TrimSuffix(text(base), "\n")}, clean: true},
		"a resolved conflict":     {ours: map[string]string{"both": text("X" + base[1:])}, theirs: map[string]string{"both": text("Y" + base[1:])}, merged: map[string]string{"both": text("XY" + base[1:])}},
		"a conflict, one side":    {ours: map[string]string{"both": text("X" + base[1:])}, theirs: map[string]string{"both": text("Y" + base[1:])}, merged: map[string]string{"both": text("X" + base[1:])}},
		"one side thrown away":    {ours: map[string]string{"one": text("A")}, theirs: map[string]string{"new": text("n")}, strategy: "ours"},
		"a part thrown away":      {ours: map[string]string{"both": text("X" + base)}, theirs: map[string]string{"both": text(base + "Z")}, merged: map[string]string{"both": text("X" + base)}},
		"a line put in":           {ours: map[string]string{"both": text("X" + base)}, theirs: map[string]string{"both": text(base + "Z")}, merged: map[string]string{"both": text("X" + base[:9] + "!" + base[9:] + "Z")}},
		"another file changed":    {ours: map[string]string{"one": text("A")}, theirs: map[string]string{"new": text("n")}, merged: map[string]string{"both": text(base + "!")}},
		"their file changed":      {ours: map[string]string{"one": text("A")}, theirs: map[string]string{"new": text("n")}, merged: map[string]string{"new": text("n!")}},
		"their change, elsewhere": {ours: map[string]string{"both": text("X" + base)}, theirs: map[string]string{"both": text(base[:15] + "!" + base[15:])}, merged: map[string]string{"both": text("X" + base[:9] + "!" + base[9:])}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newGitRepo(t, map[string]string{"one": text("abc"), "both": text(base)})
			g.run("branch", "side")
			g.write(tc.ours)
			g.run("commit", "-qm", "ours")
			g.run("checkout", "-q", "side")
			g.write(tc.theirs)
			g.run("commit", "-qm", "theirs")
			g.run("checkout", "-q", "main")
			strategy := tc.strategy
			if strategy == "" {
				strategy = "ort"
			}
			if out, err := g.try("merge", "-q", "--no-commit", "--no-ff", "-s", strategy, "side"); tc.merged == nil {
				require.NoError(t, err, out)
			}
			g.write(tc.merged)
			g.run("commit", "-qm", "merge")

			assert.Equal(t, tc.clean, g.clean("HEAD~2"))
		})
	}
}

// main and side were merged into each other, then main took back what side had
// changed. A merge that brings it in again is not clean, whichever of the two
// common ancestors GitHub looks at.
func TestCleanMerge_CrossedLines(t *testing.T) {
	t.Parallel()
	g := newGitRepo(t, map[string]string{"x": text("a"), "y": text("a")})
	g.run("branch", "side")
	g.write(map[string]string{"y": text("b")})
	g.run("commit", "-qm", "ours")
	g.run("checkout", "-q", "side")
	g.write(map[string]string{"x": text("bad")})
	g.run("commit", "-qm", "theirs")
	g.run("branch", "old")
	g.run("merge", "-q", "--no-ff", "-m", "cross", "main")
	g.run("checkout", "-q", "main")
	g.run("merge", "-q", "--no-ff", "-m", "cross", "old")
	g.write(map[string]string{"x": text("a")})
	g.run("commit", "-qm", "take x back")
	g.run("merge", "-q", "--no-commit", "--no-ff", "side")
	g.write(map[string]string{"x": text("bad")})
	g.run("commit", "-qm", "merge")
	assert.Len(t, strings.Fields(g.run("merge-base", "--all", "HEAD^1", "HEAD^2")), 2)
	assert.False(t, g.clean(g.run("rev-list", "--max-parents=0", "HEAD")))
}

func TestCleanMerge_FileModes(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"none", "executable", "symlink"} {
		t.Run(change, func(t *testing.T) {
			t.Parallel()
			g := newGitRepo(t, map[string]string{"one": text("a")})
			g.run("checkout", "-qb", "side")
			g.write(map[string]string{"new": "one"})
			g.run("commit", "-qm", "theirs")
			g.run("checkout", "-q", "main")
			g.write(map[string]string{"two": text("a")})
			g.run("commit", "-qm", "ours")
			g.run("merge", "-q", "--no-commit", "--no-ff", "side")
			switch change {
			case "executable":
				g.run("update-index", "--chmod=+x", "new")
			case "symlink":
				g.run("update-index", "--cacheinfo", "120000,"+g.run("rev-parse", "side:new")+",new")
			}
			g.run("commit", "-qm", "merge")
			assert.Equal(t, change == "none", g.clean("HEAD~2"))
		})
	}
}

func TestSameEdits_WhatCannotBeTold(t *testing.T) {
	file := func(patch string, added int) *ComparedFile {
		return &ComparedFile{Status: "modified", Patch: patch, Additions: added}
	}
	ours, theirs, merged := file("@@ -1,0 +2 @@\n+x", 1), file("@@ -9,0 +10 @@\n+y", 1), file("@@ -10,0 +11 @@\n+y", 1)
	assert.True(t, sameEdits(ours, theirs, merged))
	assert.False(t, sameEdits(ours, file("", 1), merged), "a binary or very large change has no patch")
	assert.False(t, sameEdits(ours, theirs, file("@@ -10,0 +11 @@\n+y", 2)), "the patch is not the whole change")
	odd := "@@ -9,0 +10 @@\n+\uFFFD"
	assert.False(t, sameEdits(ours, file(odd, 1), file("@@ -10,0 +11 @@\n+\uFFFD", 1)), "bytes that are no text")
	assert.False(t, sameEdits(ours, theirs, &ComparedFile{}), "the merge left it as it was")
}

func TestCleanMerge_NoAnswerIsNotClean(t *testing.T) {
	t.Parallel()
	g := newGitRepo(t, map[string]string{"one": text("a")})
	root := g.run("rev-parse", "HEAD")
	c := g.api()
	clean, err := c.CleanMerge(context.Background(), "tok", "acme", "portal", root, []string{root, root}, "")
	require.NoError(t, err)
	assert.False(t, clean, "several common ancestors")
	clean, err = c.CleanMerge(context.Background(), "tok", "acme", "portal", root, []string{root, root, root}, root)
	require.NoError(t, err)
	assert.False(t, clean, "three parents")
	_, err = c.CleanMerge(context.Background(), "tok", "acme", "portal", strings.Repeat("1", 40), []string{root, root}, root)
	require.Error(t, err, "a failed read is no answer")
}

// Two names that are no text arrive the same, so one could hide the other.
func TestTreeOf_NamesThatAreNoText(t *testing.T) {
	name := "a"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"tree":[{"path":"` + name + `","mode":"100644","type":"blob","sha":"1"}]}`))
	}))
	defer srv.Close()
	b64, _ := testKey(t)
	c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	c.APIURL = srv.URL
	files, err := c.treeOf(context.Background(), "tok", "/repos/acme/portal", strings.Repeat("1", 40))
	require.NoError(t, err)
	assert.Len(t, files, 1)
	name = "a\xff"
	files, err = c.treeOf(context.Background(), "tok", "/repos/acme/portal", strings.Repeat("1", 40))
	require.NoError(t, err)
	assert.Nil(t, files)
}
