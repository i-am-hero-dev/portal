package github

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mergeAPIOf serves what MergeOfMainAPI reads from the repo, with main as its default branch.
func (g gitRepo) mergeAPIOf() MergeOfMainAPI {
	return MergeOfMainAPI{App: g.client(func(w http.ResponseWriter, r *http.Request) {
		sha, isCommit := strings.CutPrefix(r.URL.Path, "/repos/acme/portal/git/commits/")
		var out any
		switch {
		case r.URL.Path == "/repos/acme/portal/installation":
			out = map[string]any{"id": 42}
		case r.URL.Path == "/app/installations/42/access_tokens":
			w.WriteHeader(http.StatusCreated)
			out = map[string]any{"token": "tok", "expires_at": "2030-01-01T00:00:00Z"}
		case r.URL.Path == "/repos/acme/portal":
			out = map[string]any{"default_branch": "main"}
		case r.URL.Path == "/repos/acme/portal/git/ref/heads/main":
			out = map[string]any{"object": map[string]any{"sha": g.run("rev-parse", "main")}}
		case isCommit:
			var parents []map[string]string
			for _, p := range strings.Fields(g.run("log", "-1", "--format=%P", sha)) {
				parents = append(parents, map[string]string{"sha": p})
			}
			out = map[string]any{"parents": parents}
		default:
			g.serve(w, r)
			return
		}
		assert.NoError(g.t, json.NewEncoder(w).Encode(out))
	})}
}

func TestMergeOfMain_MergedFrom(t *testing.T) {
	t.Parallel()
	for name, from := range map[string]string{"a merge of main": "main", "a merge of another branch": "other", "no merge": ""} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newGitRepo(t, map[string]string{"one": "base\n"})
			g.run("checkout", "-qb", "task")
			g.write(map[string]string{"one": "ours\n"})
			g.run("commit", "-qm", "work")
			first := g.run("rev-parse", "HEAD")
			if from != "" {
				g.run("checkout", "-q", "main")
				if from != "main" {
					g.run("checkout", "-qb", from)
				}
				g.write(map[string]string{"new": "n\n"})
				g.run("commit", "-qm", "theirs")
				g.run("checkout", "-q", "task")
				g.run("merge", "-q", "--no-ff", "-m", "merge", from)
			}

			got, agentText, err := g.mergeAPIOf().MergedFrom(t.Context(), "alice", "acme/portal", g.run("rev-parse", "HEAD"))

			require.NoError(t, err)
			assert.False(t, agentText)
			if from == "main" {
				assert.Equal(t, first, got)
				return
			}
			assert.Empty(t, got)
		})
	}
}

func TestMergeOfMain_TheDirectionAndTheFiles(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		task, after string // a file of the task, and what happens after the merge
		resolved    string // "dropped": main's side of the task's file; "added": an agent text
		agent, on   bool
	}{
		"main moved by more files than are listed": {task: "one", after: "far", on: true},
		"main has the merge already":               {task: "one", after: "merged"},
		"agent text":                               {task: ".claude/skills/a/SKILL.md", agent: true, on: true},
		"agent text dropped by the merge":          {task: ".claude/skills/a/SKILL.md", resolved: "dropped", agent: true, on: true},
		"agent text added by the merge":            {task: "one", resolved: "added", on: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			g := newGitRepo(t, map[string]string{"one": "base\n"})
			g.run("checkout", "-qb", "task")
			g.write(map[string]string{c.task: "ours\n"})
			g.run("commit", "-qm", "work")
			first := g.run("rev-parse", "HEAD")
			g.run("checkout", "-q", "main")
			g.write(map[string]string{"new": "n\n"})
			g.run("commit", "-qm", "theirs")
			g.run("checkout", "-q", "task")
			g.run("merge", "-q", "--no-ff", "-m", "merge", "main")
			switch c.resolved {
			case "dropped":
				g.run("rm", "-q", c.task)
				g.run("commit", "-q", "--amend", "--no-edit")
			case "added":
				g.write(map[string]string{".claude/skills/b/SKILL.md": "new\n"})
				g.run("commit", "-q", "--amend", "--no-edit")
			}
			head := g.run("rev-parse", "HEAD")
			g.run("checkout", "-q", "main")
			switch c.after {
			case "merged":
				g.run("merge", "-q", "--no-ff", "-m", "release", "task")
			case "far":
				many := map[string]string{}
				for i := range MaxCommitFiles + 1 {
					many[fmt.Sprintf("far/%d", i)] = "x\n"
				}
				g.write(many)
				g.run("commit", "-qm", "far")
			}

			got, agent, err := g.mergeAPIOf().MergedFrom(t.Context(), "alice", "acme/portal", head)

			require.NoError(t, err)
			assert.Equal(t, c.agent, agent)
			if c.on {
				assert.Equal(t, first, got)
				return
			}
			assert.Empty(t, got)
		})
	}
}
