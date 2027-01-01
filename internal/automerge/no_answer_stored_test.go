package automerge_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/github"
	"iamhero.dev/internal/github/githubtest"
	"iamhero.dev/pkg/faults"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// noAccess is GitHub after the App lost the repo.
type noAccess struct{}

func (noAccess) Open(context.Context, string, bson.ObjectID, string) (automerge.Repo, error) {
	return nil, automerge.ErrNoAccess
}

// The writes of the test below after "begins", in their order.
var (
	// noAccessTold holds the head while the task is told that the App cannot merge; toldIt ends that.
	noAccessTold = func(d *model.Delivery) bool { return notMergedBelow(d) && !verdictOf(d).Telling.IsZero() }
	toldIt       = func(d *model.Delivery) bool {
		return notMergedBelow(d) && verdictOf(d).Telling.IsZero() && len(d.Unanswered) == 0 && len(d.Finishes) == 0
	}
	heldBy = func(by bson.ObjectID) func(*model.Delivery) bool {
		return func(d *model.Delivery) bool { return len(d.Unanswered) == 1 && d.Unanswered[0].By == by }
	}
	// keptMerge: the look that waits stores the merge and its commit for the one that finishes it.
	keptMerge = func(d *model.Delivery) bool {
		return notMergedBelow(d) && len(d.Unanswered) == 1 && len(d.Finishes) == 1 && d.Finishes[0].By.IsZero() && d.Finishes[0].MergeSHA == squashed
	}
	beginsFinish = func(d *model.Delivery) bool {
		return notMergedBelow(d) && landed(d) && len(d.Finishes) == 1 && !d.Finishes[0].By.IsZero()
	}
	leftHold = func(d *model.Delivery) bool {
		return len(d.Unanswered) == 0 && len(d.Finishes) == 1 && d.Finishes[0].By.IsZero()
	}
)

func verdictOf(d *model.Delivery) *model.AutoMerge {
	return d.FindAutoMerge("alice/portal", 7, d.Branches[0].LastSHA)
}

// notMergedBelow: the verdict says not merged, and our sent merge is kept below it.
func notMergedBelow(d *model.Delivery) bool {
	e := verdictOf(d)
	return e != nil && e.Outcome == model.AutoMergeNotMerged && len(e.Under) == 1 && e.Under[0].Outcome == model.AutoMergeMerging
}

// The answer of the merge is lost, the App has no access for a while, and then it has:
// the stored record still knows that the merge was ours.
func TestMerge_NoAnswerIsStoredBelowTheNextVerdict(t *testing.T) {
	r := automerge.ReadyPR(t)
	act, in, comments, ctx := r.Act, r.In, r.Comments, tenant.Set(context.Background(), r.In.TenantID)
	pr := &prOnGitHub{t: t, head: in.SHA}
	app, calls := githubtest.App(t, pr.answer)
	calls.LoseAnswer(1, faults.Call(http.MethodPut, mergePath))
	act.GitHub = github.MergeAPI{App: app}
	at := utc.Now()
	act.Now = func() time.Time { return at }
	by := bson.NewObjectID()
	r.Reserves("+a", "+b") // each verdict is told once
	r.OnlyWrites()
	for _, write := range []func(*model.Delivery) bool{
		begins,               // the merge whose answer is lost
		noAccessTold, toldIt, // the access is lost
		heldBy(by),            // the report
		keptMerge,             // the look that waits
		leftHold,              // the report lets go
		beginsFinish, verdict, // the next look
	} {
		r.Write(write, stored)
	}

	_, err := act.Run(ctx, in)
	require.Error(t, err)
	at = at.Add(3 * time.Minute)
	back := act.GitHub
	act.GitHub = noAccess{}
	_, err = act.Run(ctx, in)
	require.NoError(t, err)
	act.GitHub = back

	// A report tells the task that nobody knows how the merge ended: others wait.
	change := func(do func(*model.Delivery) error) {
		_, saved, cerr := delivery.Change(ctx, act.Records, &model.Delivery{TaskID: r.Task.ID}, func(d *model.Delivery) bool { return do(d) == nil })
		require.NoError(t, cerr)
		require.True(t, saved)
	}
	change(func(d *model.Delivery) error { return d.HoldUnanswered(in.Repo, in.PR, by, act.Now()) })
	res, err := act.Run(ctx, in)
	require.NoError(t, err)
	assert.Equal(t, automerge.ActionWait, res.Action)
	require.Len(t, comments(), 1)
	change(func(d *model.Delivery) error { return d.LeaveUnanswered(by) })
	for range 2 {
		_, err = act.Run(ctx, in)
		require.NoError(t, err)
	}

	assert.Equal(t, 1, pr.merges)
	require.Len(t, comments(), 2)
	assert.Contains(t, comments()[0], "PR #7 not merged")
	assert.Equal(t, "auto-merged PR #7 after 1 checks passed", comments()[1])
	assert.True(t, verdict(r.Stored()))
}
