package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release/model"
)

// gitRepo is a real repo that also answers as GitHub's API: git makes the
// merges, the trees and the diffs.
type gitRepo struct {
	t   *testing.T
	dir string
}

func newGitRepo(t *testing.T, files map[string]string) gitRepo {
	g := gitRepo{t: t, dir: t.TempDir()}
	g.run("init", "-q", "-b", "main")
	g.write(files)
	g.run("commit", "-qm", "base")
	return g
}

func (g gitRepo) try(args ...string) (string, error) {
	all := append([]string{"-c", "user.name=alice", "-c", "user.email=alice@example.com", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=/dev/null"}, args...)
	cmd := exec.Command("git", all...) //nolint:gosec // arguments of the tests
	cmd.Dir = g.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	return strings.TrimSuffix(string(out), "\n"), err
}

func (g gitRepo) run(args ...string) string {
	g.t.Helper()
	out, err := g.try(args...)
	require.NoError(g.t, err, out)
	return out
}

// write puts the files into the index, "" removes one.
func (g gitRepo) write(files map[string]string) {
	g.t.Helper()
	add := []string{"add", "--"}
	for name, text := range files {
		if text == "" {
			g.run("rm", "-q", "--ignore-unmatch", name)
			continue
		}
		require.NoError(g.t, os.MkdirAll(filepath.Join(g.dir, filepath.Dir(name)), 0o700))
		require.NoError(g.t, os.WriteFile(filepath.Join(g.dir, name), []byte(text), 0o600))
		add = append(add, name)
	}
	if len(add) > 2 {
		g.run(add...)
	}
}

// clean asks CleanMerge about the merge at HEAD, with the ancestor that the
// commits after production give.
func (g gitRepo) clean(production string) bool {
	g.t.Helper()
	base, sha := g.run("rev-parse", production), g.run("rev-parse", "HEAD")
	lines := strings.Split(g.run("log", "--format=%H %P", base+".."+sha), "\n")
	commits := make([]model.Commit, 0, len(lines))
	for _, line := range lines {
		f := strings.Fields(line)
		commits = append(commits, model.Commit{SHA: f[0], Parents: f[1:]})
	}
	parents := commits[0].Parents
	clean, err := g.api().CleanMerge(context.Background(), "tok", "acme", "portal", sha, parents, model.CommonAncestor(commits, base, parents[0], parents[1]))
	require.NoError(g.t, err)
	return clean
}

func (g gitRepo) api() *AppClient { return g.client(g.serve) }

func (g gitRepo) serve(w http.ResponseWriter, r *http.Request) {
	var out any
	if commit, ok := strings.CutPrefix(r.URL.Path, "/repos/acme/portal/git/trees/"); ok {
		files, err := g.try("ls-tree", "-r", commit)
		if err != nil {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		list := []map[string]string{{"path": "dir", "mode": "040000", "type": "tree", "sha": commit}}
		for _, line := range strings.Split(files, "\n") {
			meta, path, _ := strings.Cut(line, "\t")
			f := strings.Fields(meta)
			list = append(list, map[string]string{"path": path, "mode": f[0], "type": f[1], "sha": f[2]})
		}
		out = map[string]any{"tree": list}
	} else {
		base, head, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/repos/acme/portal/compare/"), "...")
		ancestor := g.run("merge-base", base, head)
		commits := []map[string]string{}
		for _, sha := range strings.Fields(g.run("rev-list", ancestor+".."+head)) {
			commits = append(commits, map[string]string{"sha": sha})
		}
		out = map[string]any{"merge_base_commit": map[string]string{"sha": ancestor}, "files": g.changed(ancestor, head), "total_commits": len(commits), "commits": commits}
	}
	assert.NoError(g.t, json.NewEncoder(w).Encode(out))
}

func (g gitRepo) client(serve http.HandlerFunc) *AppClient {
	srv := httptest.NewServer(serve)
	g.t.Cleanup(srv.Close)
	b64, _ := testKey(g.t)
	c, err := NewAppClient("123", b64, bound(g.t, bindings{42: {"alice"}}))
	require.NoError(g.t, err)
	c.APIURL = srv.URL
	return c
}

func (g gitRepo) changed(from, to string) (files []ComparedFile) {
	status := map[string]string{"M": "modified", "A": "added", "D": "removed"}
	for _, line := range strings.Split(g.run("diff", "--no-renames", "--name-status", from, to), "\n") {
		letter, name, ok := strings.Cut(line, "\t")
		if !ok {
			continue
		}
		f := ComparedFile{Filename: name, Status: status[letter]}
		if _, patch, found := strings.Cut(g.run("diff", "--no-renames", from, to, "--", name), "\n@@"); found {
			f.Patch = "@@" + patch
		}
		for _, l := range strings.Split(f.Patch, "\n") {
			if strings.HasPrefix(l, "+") {
				f.Additions++
			} else if strings.HasPrefix(l, "-") {
				f.Deletions++
			}
		}
		files = append(files, f)
	}
	return files
}
