package automerge

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
)

// The reviews let the head merge, and GitHub is slow to list the commits. What is
// said meanwhile counts: nothing is merged on the word of before.
func TestMerge_AVerdictWhileTheCommitsAreRead(t *testing.T) {
	ended := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		during func(said *verdictList, asked []reaction.Record)
		then   Action // of the next look
	}{
		"a back": {func(said *verdictList, _ []reaction.Record) {
			said.add(taskmodel.ReviewBack, sha1, claudeSession, actor.TypeAgent)
		}, ActionBlock},
		"a back, its commit is still to be written": {func(said *verdictList, _ []reaction.Record) {
			said.add(taskmodel.ReviewBack, "", claudeSession, actor.TypeAgent)
		}, ActionBlock},
		"the ok is deleted": {func(said *verdictList, _ []reaction.Record) { said.list = nil }, ActionWait},
		"the back of an asked review, its comment is still to come": {func(_ *verdictList, asked []reaction.Record) {
			asked[0].State, asked[0].EndedAt = reaction.StateBack, &ended
		}, ActionBlock},
		"the same, and the review is advice": {func(_ *verdictList, asked []reaction.Record) {
			asked[0].Holds, asked[0].State, asked[0].EndedAt = tasktier.HoldsNone, reaction.StateBack, &ended
		}, ActionBlock},
		"another ok": {func(said *verdictList, _ []reaction.Record) {
			said.add(taskmodel.ReviewOK, sha1, "alice", actor.TypeUser)
		}, ActionMerge},
	} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
			asked := []reaction.Record{{ID: bson.NewObjectID(), Repo: "alice/portal", SHA: sha1, Review: tasktier.ReviewCheck, Holds: tasktier.HoldsBoth, State: reaction.StateOK}}
			w.act.Reviews = headGate(t, said, asked, w.tasks.task.ID)
			w.gh.repo.listing = func() { tc.during(said, asked) }

			got := w.run(t)
			assert.Equal(t, ActionWait, got.Action, got.Reason)
			assert.Empty(t, w.gh.repo.merges)
			assert.Empty(t, w.recs.rec.AutoMerges, "nothing says that a merge goes on")
			assert.Empty(t, w.tasks.comments)

			w.gh.repo.listing = nil
			assert.Equal(t, tc.then, w.run(t).Action)
			assert.Equal(t, tc.then == ActionMerge, len(w.gh.repo.merges) == 1)
		})
	}
}

// moving is a gate whose version is another one at every look, or not readable
// at the second.
type moving struct {
	fakeReviews
	looks int
	err   error
}

func (m *moving) Version(context.Context, bson.ObjectID) (string, error) {
	if m.looks++; m.looks == 2 && m.err != nil {
		return "", m.err
	}
	return time.Duration(m.looks).String(), nil
}

// Another look at the same head may be merging: its entry is put back.
func TestMerge_TakenBackLeavesWhatWasThere(t *testing.T) {
	for name, fails := range map[string]error{"a verdict came": nil, "the reviews cannot be read": errors.New("down")} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			other := model.AutoMerge{Repo: "alice/portal", Number: 7, SHA: sha1, Outcome: model.AutoMergeMerging, Checks: 5, At: time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)}
			w.recs.rec.AutoMerges = []model.AutoMerge{other}
			w.act.Now = func() time.Time { return other.At.Add(time.Minute) }
			w.act.Reviews = &moving{err: fails}
			got, err := w.act.Run(t.Context(), w.in)
			if fails != nil {
				require.ErrorIs(t, err, fails)
			} else {
				require.NoError(t, err)
				assert.Equal(t, ActionWait, got.Action)
			}
			assert.Empty(t, w.gh.repo.merges)
			assert.Equal(t, []model.AutoMerge{other}, w.recs.rec.AutoMerges)
		})
	}
}

// The pull request changes after it was judged and before it is merged. GitHub itself
// refuses only another head.
func TestMerge_ThePullRequestChangesBeforeIt(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(r *fakeRepo)
		then   Action // of the next look
	}{
		"it goes into another branch": {func(r *fakeRepo) { r.pr.BaseRef = "next" }, ActionBlock},
		"another head":                {func(r *fakeRepo) { r.pr.HeadSHA = strings.Repeat("e", 40) }, ActionIgnore},
		"closed":                      {func(r *fakeRepo) { r.pr.Open = false }, ActionIgnore},
		"it cannot be read":           {func(r *fakeRepo) { r.prErr = errors.New("502") }, ActionMerge},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t, taskmodel.StatusReview)
			w.gh.repo.listing = func() { tc.change(w.gh.repo) }
			got, err := w.act.Run(t.Context(), w.in)
			if w.gh.repo.prErr != nil {
				require.True(t, IsUnreadable(err), "%v", err)
			} else {
				require.NoError(t, err)
				assert.Equal(t, ActionWait, got.Action, got.Reason)
			}
			assert.Empty(t, w.gh.repo.merges)
			assert.Empty(t, w.recs.rec.AutoMerges, "nothing says that a merge goes on")

			w.gh.repo.listing, w.gh.repo.prErr = nil, nil
			assert.Equal(t, tc.then, w.run(t).Action)
			assert.Equal(t, tc.then == ActionMerge, len(w.gh.repo.merges) == 1)
		})
	}
}
