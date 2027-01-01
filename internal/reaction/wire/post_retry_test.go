//go:build integration

package wire

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymocks "iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/reaction"
	reactionmocks "iamhero.dev/internal/reaction/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

const builtSHA = "f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6f6"

// verdict is a stored verdict on work that the task reported, or on a commit for the release.
func (r *filingRig) verdict(rv *taskmodel.Review, release bool) *reaction.Record {
	rec := asked(r.reviewed.ID, builtSHA)
	rec.TaskKey, rec.ForRelease = r.reviewed.Key, release
	reads := 2 // the round and the decision; a release verdict has the first round
	if release {
		reads = 1
	}
	r.said.EXPECT().FindByTaskID(r.mine(), r.reviewed.ID).Return([]*taskmodel.Comment{reported(builtSHA)}, nil).Times(reads)
	rec = settle(r.t, r.stands(), rec, rv, reaction.StateOK)
	assert.Equal(r.t, release, rec.FileFollowUps)
	return rec
}

func (r *filingRig) stands() Stands {
	return Stands{&okStands{Tasks: r.tasks, Comments: r.said, Deliveries: deliverymocks.NewHolders(r.t), FollowUps: r.followUps()}}
}

// finish does what follows from the stored record, each time new, as another worker. With
// an error the comment is not stored: then the key of the verdict is given back.
func (r *filingRig) finish(rec *reaction.Record, refused error) error {
	records, tasks, said := reactionmocks.NewRecords(r.t), reactionmocks.NewTasks(r.t), reactionmocks.NewSaid(r.t)
	key := "reaction-" + rec.ID.Hex() + "-verdict"
	records.EXPECT().Get(mock.Anything, rec.ID).Return(copyOf(r.t, rec), nil).Once()
	said.EXPECT().Reserve(mock.Anything, rec.TaskID, key).Return(true, nil).Once()
	tasks.EXPECT().Review(mock.Anything, rec.TaskID, mock.Anything).RunAndReturn(func(ctx context.Context, id bson.ObjectID, rv *taskmodel.Review) error {
		_, err := r.comments.CreateReview(ctx, id.Hex(), rv)
		return err
	}).Once()
	if refused == nil {
		records.EXPECT().Published(mock.Anything, rec.ID, rec.Last().RunID).Return(nil).Once()
	}
	switch {
	case refused != nil:
		said.EXPECT().Release(mock.Anything, rec.TaskID, key).Return(nil).Once()
		r.said.EXPECT().Create(r.mine(), mock.Anything).Return(refused).Once()
	case rec.ForRelease:
		records.EXPECT().Finished(mock.Anything, rec.ID).Return(nil).Once()
	default:
		tasks.EXPECT().RestoreReview(mock.Anything, rec.TaskID).Return(nil).Once()
	}
	if !rec.ForRelease { // an own verdict is decided again when it is posted
		r.says(r.reviewed, reported(builtSHA))
	}
	r.reads(r.reviewed, 2) // to file and to store the comment
	stands := r.stands()
	e := &reaction.Effects{Records: records, Tasks: tasks, Said: said, OKStands: stands.OKStands, File: stands.File}
	return e.Finish(r.ctx, rec.ID)
}

// The follow-ups are filed and the comment after them cannot be written: the next try has
// only the record that is stored, and finds the task that has them.
func TestPost_ARetryAfterFilingFindsTheTask(t *testing.T) {
	for name, release := range map[string]bool{"an own verdict": false, "one set aside, for the release": true} {
		t.Run(name, func(t *testing.T) {
			r, points := newFilingRig(t), longPoints()[:3]
			rec := r.verdict(&taskmodel.Review{Verdict: taskmodel.ReviewBack, Summary: "read it", Points: points}, release)
			filed := r.filesNew(r.reviewed, 2)
			require.ErrorIs(t, r.finish(rec, errWrite), errWrite)
			r.filedOnce(filed, r.reviewed, points)

			r.finds(filed)
			said := r.storesComment()
			require.NoError(t, r.finish(rec, nil))
			assert.Equal(t, filed.Key, said.Review.FollowUpTask)
			assert.Len(t, said.Review.FollowUps, len(points))
		})
	}
}

// The workflow files the follow-ups of a stored verdict and its comment is not stored. By
// the next try somebody has the task that collects them. The try finds that task again,
// writes nothing to it and makes no other.
func TestPost_ARetryFindsItsFiling(t *testing.T) {
	move := func(status string) func(*taskmodel.Task) {
		return func(tk *taskmodel.Task) { tk.Status = status }
	}
	for name, taken := range map[string]func(*taskmodel.Task){
		"nobody has it": func(*taskmodel.Task) {},
		"claimed":       claim,
		"in progress":   move(taskmodel.StatusInProgress),
		"done":          move(taskmodel.StatusDone),
		"cancelled":     move(taskmodel.StatusCancelled),
		"deleted": func(tk *taskmodel.Task) {
			at := utc.Now()
			tk.DeletedAt = &at
		},
	} {
		for _, release := range []bool{false, true} { // an own verdict, and one that was set aside
			t.Run(name+map[bool]string{true: ", for the release"}[release], func(t *testing.T) {
				r := newFilingRig(t)
				rec := r.verdict(&taskmodel.Review{Verdict: taskmodel.ReviewOK, Summary: "fine",
					FollowUps: []taskmodel.ReviewPoint{{Severity: taskmodel.SeverityShould, What: "missing retry test"}, {Severity: taskmodel.SeverityShould, What: "missing timeout test"}}}, release)
				collector := r.filesNew(r.reviewed, 2)
				require.ErrorIs(t, r.finish(rec, errWrite), errWrite)
				require.Len(t, collector.FiledPoints, 2)
				taken(collector)

				// No second task and no update of this one are expected.
				r.finds(collector)
				posted := r.storesComment()
				require.NoError(t, r.finish(rec, nil))
				assert.Equal(t, collector.Key, posted.Review.FollowUpTask)
				assert.Len(t, posted.Review.FollowUps, 2)
			})
		}
	}
}

func TestPost_MixedRetry(t *testing.T) {
	for _, moved := range []bool{false, true} {
		r := newFilingRig(t)
		rv := &taskmodel.Review{Verdict: "ok", Summary: "fine", FollowUps: []taskmodel.ReviewPoint{{Severity: "nit", What: "typo"}, {Severity: "should", What: "old", CoveredBy: "DEMO-3", Destination: "DEMO-3"}}}
		work := taskmodel.ReviewPoint{Severity: "should", Likelihood: "sometimes", What: "new"}
		if moved {
			rv.Verdict = "back"
			rv.Points = []taskmodel.ReviewPoint{work}
		} else {
			rv.FollowUps = append(rv.FollowUps, work)
		}
		rec := r.verdict(rv, false)
		collector := r.filesNew(r.reviewed, 2)
		require.ErrorIs(t, r.finish(rec, errWrite), errWrite)
		require.Len(t, collector.FiledPoints, 1)
		require.Contains(t, collector.Description, "new")
		r.finds(collector)
		posted := r.storesComment()
		require.NoError(t, r.finish(rec, nil))
		require.Contains(t, posted.Body, "DEMO-3")
		require.Contains(t, posted.Body, "typo")
		require.Equal(t, collector.Key, posted.Review.FollowUpTask)
	}
}
