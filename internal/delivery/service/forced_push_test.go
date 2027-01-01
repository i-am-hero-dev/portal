package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/prcommits"
	"iamhero.dev/pkg/tenant"
)

// listed is GitHub's list of a pull request's commits, read at once.
type listed struct {
	w       *branchWorld
	shas    []string
	history []string // of the merged head, the oldest first
}

func (l listed) PRCommits(context.Context, string, string, int) ([]prcommits.Commit, error) {
	return onTop(l.shas), nil
}

func (l listed) History(context.Context, string, string, string) ([]prcommits.Commit, error) {
	return onTop(l.history), nil
}

// onTop makes each commit on top of the one before it.
func onTop(shas []string) []prcommits.Commit {
	list := make([]prcommits.Commit, 0, len(shas))
	parent := sha("0")
	for _, s := range shas {
		list = append(list, prcommits.Commit{SHA: s, Parents: []string{parent}})
		parent = s
	}
	return list
}

func (l listed) Read(ctx context.Context, id bson.ObjectID, repo string, number int) error {
	a := &prcommits.Activity{GitHub: l, Records: l.w.store}
	return a.Run(ctx, prcommits.Input{TenantID: tenant.MustGet(ctx), TaskID: id.Hex(), Repo: repo, PR: number})
}

// The branch has a and b, then a forced push puts c in the place of b, or of
// both. GitHub sends the same event for the two: before is b and the only commit
// is c. What stayed on the branch is known from the list of the pull request.
func TestService_ForcedPushThatKeepsAnAncestor(t *testing.T) {
	const branch = "hero/DEMO-1"
	for name, tt := range map[string]struct {
		list []string
		a    bool
	}{
		"the last commit is amended": {list: []string{sha("a"), sha("c")}, a: true},
		"both are replaced":          {list: []string{sha("c")}, a: false},
	} {
		for _, mergeFirst := range []bool{false, true} {
			w := newBranchWorld(t)
			w.svc.SetMergedCommits(listed{w: w, shas: tt.list})
			w.push(branch, delivery.PushCommit{SHA: sha("a"), Message: "one"}, delivery.PushCommit{SHA: sha("b"), Message: "two"})
			if mergeFirst {
				w.merged(3, branch, "c", "e")
			}
			w.send(&delivery.Push{Before: sha("b"), Forced: true, Ref: "refs/heads/" + branch, Commits: []delivery.PushCommit{{SHA: sha("c"), Message: "two again"}}})
			if !mergeFirst {
				w.merged(3, branch, "c", "e")
			}
			w.requireLive(map[string]bool{"a": false, "c": false, "e": false}, name+", not deployed")
			w.deploy(sha("e"))
			w.requireLive(map[string]bool{"a": tt.a, "b": false, "c": true, "e": true}, name)
		}
	}
}

// c replaced a branch of 250 commits up to b, and the first list GitHub gives is
// still the old one: as long as a list gets, and without c.
func TestService_FullListFromBeforeAForcedPush(t *testing.T) {
	const branch = "hero/DEMO-1"
	old := make([]string, prcommits.MaxListed)
	for i := range old {
		old[i] = fmt.Sprintf("%040d", i)
	}
	old[len(old)-1] = sha("b")
	w := newBranchWorld(t)
	w.svc.SetMergedCommits(listed{w: w, shas: old, history: []string{sha("d"), sha("c")}})
	w.push(branch, delivery.PushCommit{SHA: sha("b"), Message: "old"})
	w.send(&delivery.Push{Before: sha("b"), Forced: true, Ref: "refs/heads/" + branch, Commits: []delivery.PushCommit{{SHA: sha("c"), Message: "new"}}})
	w.merged(3, branch, "c", "e")
	w.svc.SetMergedCommits(listed{w: w, shas: []string{sha("c")}})
	w.merged(3, branch, "c", "e") // GitHub sends it again
	w.deploy(sha("e"))
	w.requireLive(map[string]bool{"b": false, "c": true, "e": true}, "the old list came first")
}

type noStart struct{ asked int }

func (n *noStart) Read(context.Context, bson.ObjectID, string, int) error {
	n.asked++
	return errors.New("temporal is down")
}

// Only a merge asks for the list. When the read cannot be started the webhook
// fails, so the event can be sent again; the merge itself is recorded.
func TestService_MergedCommitsAreAskedForOnce(t *testing.T) {
	w, n := newBranchWorld(t), &noStart{}
	w.svc.SetMergedCommits(n)
	w.pull(delivery.PullRequest{Number: 3, Title: "x", Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	require.Zero(t, n.asked)

	ev := delivery.PullRequest{
		Installation: heroInstall, Repo: "acme/app", DefaultBranch: "main", BaseBranch: "main", Number: 3, Title: "x", Action: "closed",
		State: "closed", Merged: true, HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), MergeSHA: sha("e"),
	}
	require.ErrorContains(t, w.svc.PullRequest(t.Context(), &ev), "temporal is down")
	require.Equal(t, 1, n.asked)
	require.Equal(t, sha("e"), w.rec("DEMO-1").PRs[0].MergeSHA)

	w.svc.SetMergedCommits(listed{w: w, shas: []string{sha("a")}})
	require.NoError(t, w.svc.PullRequest(t.Context(), &ev))
	w.svc.SetMergedCommits(n)
	require.NoError(t, w.svc.PullRequest(t.Context(), &ev), "the list is there: it is not asked for again")
	require.Equal(t, 1, n.asked)
}

func (m memStore) WithPRBranch(ctx context.Context, projectID bson.ObjectID, branch string) ([]model.Delivery, error) {
	var out []model.Delivery
	for k, d := range m {
		if strings.HasPrefix(k, tenant.MustGet(ctx)) && d.ProjectID == projectID && slices.ContainsFunc(d.PRs, func(p model.PR) bool { return p.Branch == branch }) {
			out = append(out, *d)
		}
	}
	return out, nil
}
