package automerge_test

import (
	"context"
	"fmt"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/github"
	"iamhero.dev/internal/github/githubtest"
	"iamhero.dev/pkg/faults"
)

const (
	squashed  = "9999999999999999999999999999999999999999"
	repoPath  = "/repos/alice/portal"
	mergePath = repoPath + "/pulls/7/merge"
)

// prOnGitHub is GitHub with one pull request that is ready to merge.
type prOnGitHub struct {
	t      *testing.T
	head   string
	merges int
}

func (g *prOnGitHub) answer(r *http.Request) *http.Response {
	switch r.Method + " " + r.URL.Path {
	case "GET " + repoPath:
		return githubtest.JSON(http.StatusOK, `{"default_branch":"main"}`)
	case "GET " + repoPath + "/git/ref/heads/main": // so it has no files with rules
		return githubtest.JSON(http.StatusConflict, `{"message":"Git Repository is empty."}`)
	case "GET " + repoPath + "/pulls/7":
		state, commit := "open", ""
		if g.merges > 0 {
			state, commit = "closed", squashed
		}
		return githubtest.JSON(http.StatusOK, fmt.Sprintf(`{"number":7,"state":%q,"merged":%t,"merge_commit_sha":%q,"mergeable_state":"clean",
			"head":{"sha":%q,"ref":"hero/HERO-9","repo":{"full_name":"alice/portal"}},
			"base":{"ref":"main","repo":{"full_name":"alice/portal","default_branch":"main"}}}`, state, g.merges > 0, commit, g.head))
	case "GET " + repoPath + "/pulls/7/commits":
		return githubtest.JSON(http.StatusOK, `[{"commit":{"message":"fix: x"},"parents":[{"sha":"a"}]}]`)
	case "GET " + repoPath + "/commits/" + g.head + "/check-runs":
		return githubtest.JSON(http.StatusOK, fmt.Sprintf(`{"total_count":1,"check_runs":[{"name":"test","status":"completed","conclusion":"success","app":{"id":%d}}]}`, automerge.GitHubActionsAppID))
	case "PUT " + mergePath:
		g.merges++
		return githubtest.JSON(http.StatusOK, fmt.Sprintf(`{"merged":true,"sha":%q}`, squashed))
	}
	g.t.Errorf("unexpected call: %s %s", r.Method, r.URL.Path)
	return githubtest.JSON(http.StatusNotFound, `{}`)
}

// The writes of one merge, in their order. A look that cannot end it after it was recorded
// writes letsGo, and the next look records it as its own.
var (
	begins = func(d *model.Delivery) bool { return outcome(d) == model.AutoMergeMerging && len(d.PRs) == 0 }
	merged = func(d *model.Delivery) bool {
		return outcome(d) == model.AutoMergeMerging && landed(d) && !d.Finishes[0].By.IsZero()
	}
	letsGo = func(d *model.Delivery) bool {
		return outcome(d) == model.AutoMergeMerging && landed(d) && d.Finishes[0].By.IsZero()
	}
	verdict = func(d *model.Delivery) bool { return outcome(d) == model.AutoMergeMerged && landed(d) }
)

func outcome(d *model.Delivery) string {
	if e := d.FindAutoMerge("alice/portal", 7, d.Branches[0].LastSHA); e != nil {
		return e.Outcome
	}
	return ""
}

func landed(d *model.Delivery) bool { return d.LandedIn(map[string]bool{squashed: true}) }

func stored() (bool, error)     { return true, nil }
func refused() (bool, error)    { return false, faults.ErrInjected }
func lostAnswer() (bool, error) { return true, faults.ErrInjected }

// Something fails around the merge. The first try ends with an error, and the retry
// finishes it: merged once, told once, and recorded with the commit it made.
func TestMerge_FaultsAroundTheMerge(t *testing.T) {
	merge := faults.Call(http.MethodPut, mergePath)
	for name, writes := range map[string]func(r *automerge.Ready, gh *faults.Transport, stop func()){
		"the answer of the merge is lost": func(r *automerge.Ready, gh *faults.Transport, _ func()) {
			gh.LoseAnswer(1, merge)
			r.Write(begins, stored)
			r.Write(merged, stored)
			r.Write(verdict, stored)
		},
		"the pull request is not stored as merged": func(r *automerge.Ready, _ *faults.Transport, _ func()) {
			r.Write(begins, stored)
			r.Write(merged, refused)
			r.Write(merged, stored)
			r.Write(verdict, stored)
		},
		"the verdict is not stored": func(r *automerge.Ready, _ *faults.Transport, _ func()) {
			r.Reserves("+a", "-a")
			r.Write(begins, stored)
			r.Write(merged, stored)
			r.Write(verdict, refused)
			r.Write(letsGo, stored)
			r.Write(merged, stored)
			r.Write(verdict, stored)
		},
		"the answer of write 2 is lost": func(r *automerge.Ready, _ *faults.Transport, _ func()) {
			r.Write(begins, stored)
			r.Write(merged, lostAnswer)
			r.Write(letsGo, stored)
			r.Write(merged, stored)
			r.Write(verdict, stored)
		},
		"the answer of write 3 is lost": func(r *automerge.Ready, _ *faults.Transport, _ func()) {
			r.Write(begins, stored)
			r.Write(merged, stored)
			r.Write(verdict, lostAnswer)
		},
		"stopped after the merge": func(r *automerge.Ready, gh *faults.Transport, stop func()) {
			gh.After(1, merge, stop)
			r.Write(begins, stored)
			r.Write(merged, stored)
			r.Write(verdict, stored)
		},
		"stopped after write 2": func(r *automerge.Ready, _ *faults.Transport, stop func()) {
			r.Write(begins, stored)
			r.Write(merged, func() (bool, error) { stop(); return true, nil })
			r.Write(letsGo, stored)
			r.Write(merged, stored)
			r.Write(verdict, stored)
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := automerge.ReadyPR(t)
			pr := &prOnGitHub{t: t, head: r.In.SHA}
			app, calls := githubtest.App(t, pr.answer)
			r.Act.GitHub = github.MergeAPI{App: app}
			try, stop := faults.CancelAfter(t, context.Background(), 1)
			r.OnlyWrites()
			writes(r, calls, stop)

			_, err := r.Act.Run(try, r.In)
			require.Error(t, err)
			assert.Equal(t, 1, pr.merges)
			_, err = r.Act.Run(context.Background(), r.In)
			require.NoError(t, err)

			assert.Equal(t, 1, pr.merges, "merged once")
			assert.Equal(t, []string{"auto-merged PR #7 after 1 checks passed"}, r.Comments(), "told once")
			assert.True(t, verdict(r.Stored()))
		})
	}
}
