package refresh_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	"iamhero.dev/internal/release/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// A commit of texts ships without a task and a review; GitHub is asked about its
// files once, and again only after a failure.
func TestRelease_TextOnlyCommit(t *testing.T) {
	r, gh := released()
	gh.add("a", "docs: how to deploy")
	files := map[string][]string{sha("a"): {"docs/deploy.md", ".claude/skills/demo/SKILL.md"}, sha("b"): {"docs/a.md", "main.go"}, sha("c"): {"docs/a.md"}}
	gh.files, gh.noFile = files, errors.New("github is down")
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Contains(t, a.Blocked.Detail, "not read yet")
	gh.noFile = nil
	got, _ = reread(t, &r, gh)
	assert.Equal(t, "a", got)
	assert.True(t, r.line.Commits[0].TextOnly)

	gh.add("b", "chore: code and a page")
	got, a = reread(t, &r, gh)
	assert.Equal(t, "a", got)
	assert.Equal(t, release.ReasonNoTask, a.Blocked.Reason)
	assert.Equal(t, []string{"a", "a", "b"}, gh.asked, "a commit does not change")

	cut, other := released()
	other.files, other.cut = files, map[string]bool{sha("c"): true}
	other.add("c", "docs: a lot")
	got, _ = reread(t, &cut, other)
	assert.Empty(t, got, "GitHub cut the list, so code may be missing in it")
}

func by(c *taskmodel.Comment, author string) *taskmodel.Comment {
	c.AuthorID = author
	return c
}

// The ok of a Codex session on a commit without a task, given on any task of the
// project, lets it ship. Another client or a task of another project does not.
func TestRelease_CodexAcceptsACommitWithoutATask(t *testing.T) {
	r, gh := released()
	gh.add("a", "chore: a script")
	gh.files = map[string][]string{sha("a"): {"scripts/a.sh"}}
	foreign := &taskmodel.Task{ID: bson.NewObjectID(), Key: "OTHER-1", TenantID: "alice", ProjectID: bson.NewObjectID()}
	r.reviewed, r.tasks = []bson.ObjectID{foreign.ID}, []*taskmodel.Task{foreign}
	got, a := reread(t, &r, gh)
	assert.Empty(t, got)
	assert.Equal(t, release.ReasonNoTask, a.Blocked.Reason)

	r.reviewed, r.tasks = []bson.ObjectID{taskIDs["DEMO-1"]}, []*taskmodel.Task{task("DEMO-1")}
	says(&r, by(verdict("DEMO-1", taskmodel.ReviewOK, "bbbbbbbb"), "agent:k1#codex-1"), by(ok("DEMO-1", "a"), "agent:k1#claude-1"))
	assert.Contains(t, offers(t, r, "").Blocked.Detail, "not of a Codex session")

	says(&r, by(verdict("DEMO-1", taskmodel.ReviewOK, "aaaaaaaa"), "agent:k1#codex-1"))
	st := newSite(t, r).state()
	assert.Equal(t, sha("a"), st.Answer.Candidate.SHA)
	assert.Equal(t, []string{"DEMO-1"}, st.Standings[0].Tasks)
}

// A back at b keeps the ok of a only when b surely has code. What was read before
// that was kept is read once more.
func TestRelease_ABackAfterLaterWork(t *testing.T) {
	for name, tc := range map[string]struct {
		files     []string
		cut       bool
		candidate string
	}{
		"code":                {files: []string{"docs/a.md", "main.go"}, candidate: "a"},
		"a cut list, code":    {files: []string{"docs/a.md", "main.go"}, cut: true, candidate: "a"},
		"texts":               {files: []string{"docs/a.md"}},
		"a cut list of texts": {files: []string{"docs/a.md"}, cut: true},
		"an empty commit":     {},
	} {
		t.Run(name, func(t *testing.T) {
			r, gh := released(ok("DEMO-1", "a"), codexBack("DEMO-1", "b"))
			gh.files = map[string][]string{sha("a"): {"main.go"}, sha("b"): tc.files}
			gh.cut = map[string]bool{sha("b"): tc.cut}
			gh.add("a", "feat: one (DEMO-1)")
			gh.add("b", "feat: more of it (DEMO-1)")
			got, a := reread(t, &r, gh)
			assert.Equal(t, tc.candidate, got)
			assert.Equal(t, release.ReasonBack, a.Blocked.Reason)
			asked := len(gh.asked)

			r.line.Commits = append([]model.Commit(nil), r.line.Commits...)
			for i := range r.line.Commits { // as an older version stored it
				r.line.Commits[i].CodeRead, r.line.Commits[i].HasCode = false, false
			}
			for range 2 {
				got, _ = reread(t, &r, gh)
				assert.Equal(t, tc.candidate, got)
			}
			assert.Len(t, gh.asked, asked+2, "each commit once more, then never again")
		})
	}
}
