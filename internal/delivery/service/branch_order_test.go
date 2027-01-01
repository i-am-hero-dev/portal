package service

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/delivery"
)

// A commit made before a deploy and pushed to main after it is not live, whether
// or not its message names the task.
func TestService_CommitThatLandsAfterTheDeploy(t *testing.T) {
	for name, msg := range map[string]string{"by its branch": "wip", "by its message": "fix: x (DEMO-1)"} {
		t.Run(name, func(t *testing.T) {
			w := newBranchWorld(t)
			w.push("main", delivery.PushCommit{SHA: sha("a"), Message: "feat: y (DEMO-1)"})
			branch := delivery.PushCommit{SHA: sha("b"), Message: msg, At: w.now}
			w.push("hero/DEMO-1", branch)
			w.deploy(sha("a"))
			assert.True(t, w.rec("DEMO-1").Live(), "a commit on a branch changes nothing")

			w.now = w.now.Add(time.Hour)
			branch.Known = true
			w.pushAsMade("main", branch)
			assert.False(t, w.rec("DEMO-1").Live())
			assert.False(t, isLive(w.rec("DEMO-1"), sha("b")))
			w.deploy(sha("b"))
			assert.True(t, w.rec("DEMO-1").Live())
			assert.True(t, isLive(w.rec("DEMO-1"), sha("b")))
		})
	}
}

// The commits were on a branch without a key first, so the record has none of
// them. Their checks still start the merge of the open pull request.
func TestService_CheckRun_HeadThatWasPushedBefore(t *testing.T) {
	w := newBranchWorld(t)
	auto := &autoTrigger{}
	w.svc.SetAutoMerge(auto)
	w.push("wip", delivery.PushCommit{SHA: sha("a"), Message: "one"})
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("a"), Message: "one", Known: true})
	run := delivery.CheckRun{Installation: heroInstall, Repo: "Acme/App", Name: "test", SHA: sha("a"), Conclusion: "success"}
	require.NoError(t, w.svc.CheckRun(context.Background(), run))
	assert.Empty(t, auto.got)
	w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	require.NoError(t, w.svc.CheckRun(context.Background(), run))
	require.Len(t, auto.got, 1)
	assert.Equal(t, 3, auto.got[0].PR)
}

// A pull request from a fork may name the task and take the name of its branch,
// and a new branch may start at a commit of main. Neither gives the task a check.
func TestService_CheckRun_HeadOfAForkOrOfMain(t *testing.T) {
	w := newBranchWorld(t)
	auto := &autoTrigger{}
	w.svc.SetAutoMerge(auto)
	w.push("hero/DEMO-1", delivery.PushCommit{SHA: sha("b"), Message: "from main", Known: true})
	w.pull(delivery.PullRequest{Number: 3, Action: "opened", HeadBranch: "hero/DEMO-1", HeadSHA: sha("a"), BaseBranch: "main"})
	for _, c := range []string{"a", "b"} {
		run := delivery.CheckRun{Installation: heroInstall, Repo: "acme/app", Name: "test", SHA: sha(c), Conclusion: "success"}
		require.NoError(t, w.svc.CheckRun(context.Background(), run))
	}
	assert.Empty(t, auto.got)
}

type autoTrigger struct{ got []delivery.AutoMergeRequest }

func (a *autoTrigger) Trigger(_ context.Context, r delivery.AutoMergeRequest) error { //nolint:gocritic // the interface passes it by value
	a.got = append(a.got, r)
	return nil
}

func (a *autoTrigger) Again(ctx context.Context, r delivery.AutoMergeRequest) error { //nolint:gocritic // the interface passes it by value
	return a.Trigger(ctx, r)
}
