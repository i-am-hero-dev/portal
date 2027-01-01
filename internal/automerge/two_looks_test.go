package automerge

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

// lastLook runs a function just before a look reads the reviews once more, when
// its "merging" entry is written and GitHub is not called yet.
type lastLook struct {
	Reviews
	looks int
	then  func()
}

func (l *lastLook) Version(ctx context.Context, task bson.ObjectID) (string, error) {
	if l.looks++; l.looks == 2 {
		l.then()
	}
	return l.Reviews.Version(ctx, task)
}

// secondLook is another look at the pull request of w in the same millisecond.
func secondLook(w *world, reviews Reviews) *Activity {
	b := *w.act
	b.Reviews = reviews
	return &b
}

// Two looks are about to merge when a back is saved. Both take their entry back,
// in either order, and the next look says why the pull request is not merged.
func TestMerge_TwoLooksAndABack(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	for name, firstEndsFirst := range map[string]bool{"the first look ends first": true, "the second look ends first": false} {
		t.Run(name, func(t *testing.T) {
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
			w.act.Now = func() time.Time { return at }
			ready, goOn, ended := make(chan struct{}), make(chan struct{}), make(chan Result, 1)
			second := secondLook(w, &lastLook{Reviews: headGate(t, said, nil, w.tasks.task.ID), then: func() { close(ready); <-goOn }})
			w.act.Reviews = &lastLook{Reviews: headGate(t, said, nil, w.tasks.task.ID), then: func() {
				go func() {
					res, err := second.Run(context.Background(), w.in)
					assert.NoError(t, err)
					ended <- res
				}()
				<-ready // both entries are written
				said.add(taskmodel.ReviewBack, sha1, claudeSession, actor.TypeAgent)
				if !firstEndsFirst {
					close(goOn)
					res := <-ended
					ended <- res
				}
			}}
			assert.Equal(t, ActionWait, w.run(t).Action)
			if firstEndsFirst {
				require.Len(t, w.recs.rec.AutoMerges, 1, "the second look has not ended")
				close(goOn)
			}
			assert.Equal(t, ActionWait, (<-ended).Action)
			assert.Empty(t, w.gh.repo.merges)
			assert.Empty(t, w.recs.rec.AutoMerges, "nothing says that a merge goes on")

			w.act.Reviews = headGate(t, said, nil, w.tasks.task.ID)
			assert.Equal(t, ActionBlock, w.run(t).Action)
			assert.Len(t, w.tasks.comments, 1, "the task says why it is not merged")
		})
	}
}

// The first look has called GitHub when the back is saved: the second takes back
// only its own entry, so the merge that goes on is still in the record.
func TestMerge_ALookThatMergesKeepsItsEntry(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
	said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
	w.act.Now, w.act.Reviews = func() time.Time { return at }, headGate(t, said, nil, w.tasks.task.ID)
	second := secondLook(w, &lastLook{Reviews: headGate(t, said, nil, w.tasks.task.ID), then: func() {
		said.add(taskmodel.ReviewBack, sha1, claudeSession, actor.TypeAgent)
	}})
	w.gh.repo.during = func() {
		w.gh.repo.pr = okPR() // GitHub is not done yet
		mine := w.recs.rec.AutoMerges[0].Attempt
		res, err := second.Run(context.Background(), w.in)
		require.NoError(t, err)
		assert.Equal(t, ActionWait, res.Action)
		require.Len(t, w.recs.rec.AutoMerges, 1)
		assert.Equal(t, model.AutoMergeMerging, w.recs.rec.AutoMerges[0].Outcome)
		assert.Equal(t, mine, w.recs.rec.AutoMerges[0].Attempt)
	}
	assert.Equal(t, ActionMerge, w.run(t).Action)
	assert.Equal(t, []string{sha1}, w.gh.repo.merges)
	assert.Equal(t, model.AutoMergeMerged, w.recs.rec.AutoMerges[0].Outcome)
}

// The older look sees the back and stops while GitHub merges for the newer one,
// whose answer is lost: the merge is finished as the newer one's.
func TestMerge_TheOlderLookStopsAndTheAnswerIsLost(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
	said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
	w.act.Now = func() time.Time { return at }
	second := secondLook(w, headGate(t, said, nil, w.tasks.task.ID))
	w.act.Reviews = &lastLook{Reviews: headGate(t, said, nil, w.tasks.task.ID), then: func() {
		w.gh.repo.checks = append(okChecks(), Check{Name: "e2e", Status: "completed", Conclusion: "success", AppID: okChecks()[0].AppID})
		w.gh.repo.lost = errors.New("connection reset")
		_, err := second.Run(context.Background(), w.in)
		require.ErrorContains(t, err, "connection reset")
		said.add(taskmodel.ReviewBack, sha1, claudeSession, actor.TypeAgent)
	}}
	assert.Equal(t, ActionWait, w.run(t).Action)
	require.Len(t, w.gh.repo.merges, 1)
	passed := len(w.gh.repo.checks)
	assert.Equal(t, passed, w.recs.rec.AutoMerges[0].Checks, "the entry of the newer look is there")

	res, err := second.Run(context.Background(), w.in)
	require.NoError(t, err)
	assert.Equal(t, ActionMerge, res.Action)
	assert.Equal(t, model.AutoMergeMerged, w.recs.rec.AutoMerges[0].Outcome)
	assert.Equal(t, passed, w.recs.rec.AutoMerges[0].Checks)
}

// GitHub refuses one look while the call of the other is on its way.
func TestMerge_OneLookIsRefusedWhileAnotherMerges(t *testing.T) {
	refusal := fmt.Errorf("%w (merge already in progress)", ErrMergeRefused)
	for name, lost := range map[string]error{"the other merges": nil, "the answer of the other is lost": errors.New("connection reset"), "the other is refused too": refusal} {
		t.Run(name, func(t *testing.T) {
			at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
			w, said := newWorld(t, taskmodel.StatusReview), newVerdicts(t, "")
			said.add(taskmodel.ReviewOK, sha1, codexSession, actor.TypeAgent)
			w.act.Now, w.act.Reviews, w.gh.repo.lost = func() time.Time { return at }, headGate(t, said, nil, w.tasks.task.ID), lost
			second := secondLook(w, headGate(t, said, nil, w.tasks.task.ID))
			w.gh.repo.during = func() {
				merged := w.gh.repo.pr
				w.gh.repo.pr, w.gh.repo.mergeErr = okPR(), refusal
				res, err := second.Run(context.Background(), w.in)
				require.NoError(t, err)
				assert.Equal(t, ActionWait, res.Action, "it looks again")
				assert.Empty(t, w.tasks.comments, "nobody knows yet that it is not merged")
				require.Len(t, w.recs.rec.AutoMerges, 1)
				assert.Equal(t, model.AutoMergeMerging, w.recs.rec.AutoMerges[0].Outcome)
				assert.Empty(t, w.recs.rec.AutoMerges[0].Under)
				w.gh.repo.mergeErr = nil
				if lost == nil || !errors.Is(lost, ErrMergeRefused) {
					w.gh.repo.pr = merged
				}
			}
			res, err := w.act.Run(context.Background(), w.in)
			if errors.Is(lost, ErrMergeRefused) {
				require.NoError(t, err)
				assert.Equal(t, refusedWait, res.Reason)
				w.gh.repo.pr, w.gh.repo.mergeErr, w.in.LastMerge = okPR(), refusal, true
				res = w.run(t)
				assert.Equal(t, ActionBlock, res.Action)
				assert.Equal(t, model.AutoMergeNotMerged, w.recs.rec.AutoMerges[0].Outcome)
				require.Len(t, w.tasks.comments, 1)
				assert.Contains(t, w.tasks.comments[0], "merge already in progress")
				return
			}
			if lost != nil {
				require.Error(t, err)
				res = w.run(t)
			}
			assert.Equal(t, ActionMerge, res.Action)
			assert.Equal(t, model.AutoMergeMerged, w.recs.rec.AutoMerges[0].Outcome)
			require.Len(t, w.tasks.comments, 1)
			assert.Contains(t, w.tasks.comments[0], "auto-merged")
		})
	}
}
