package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	taskmodel "iamhero.dev/internal/task/model"
)

// rvNewerCommit is what the record answers to the accept of a verdict on a replaced commit.
func rvNewerCommit(_ context.Context, q *reaction.Request) (*reaction.Request, error) {
	late := *q
	late.Open, late.Replaced = false, true
	return &late, nil
}

// The verdict on a commit that a newer one replaced is a record alone, also the back of a
// reviewer whose ok is on the record: the ok stands and nothing is filed.
func TestReplacedReview_LeavesARecordAlone(t *testing.T) {
	for name, c := range map[string]struct {
		verdict         string
		named, okBefore bool
	}{
		"a back with the id":                 {verdict: taskmodel.ReviewBack, named: true},
		"an ok without the id":               {verdict: taskmodel.ReviewOK},
		"a back on its own ok, with the id":  {verdict: taskmodel.ReviewBack, named: true, okBefore: true},
		"a back on its own ok, without them": {verdict: taskmodel.ReviewBack, okBefore: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			if c.okBefore {
				v.said = []*taskmodel.Comment{rvOK("tok-codex#"+rvCodex, rvSHA)}
			}
			v.cfg.FollowUps = mocks.NewFollowUps(t) // nothing may be filed
			rec, id := v.rvRecord("both")
			v.asked(rec).EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvNewerCommit).Once()
			stored := v.stores()
			v.leaves(rec, true)

			args := v.verdict("", c.verdict)
			args["session_id"], args["follow_ups"] = rvCodex, rvFinding("should", "a second case")
			if c.named {
				args["review_id"] = id
			}
			text := v.serve().must("review_task", args)
			assert.Contains(t, text, "a newer commit replaced")
			assert.NotContains(t, text, `"follow_up_task"`)
			assert.True(t, stored.review.Late && stored.review.Foreign)
			assert.Empty(t, stored.review.TakesBack+stored.review.FollowUpTask)
		})
	}
}

// The newer commit comes while the hub is storing the verdict: it is marked late and
// makes no work.
func TestReplacedReview_WhileTheVerdictIsStored(t *testing.T) {
	for _, verdict := range []string{taskmodel.ReviewOK, taskmodel.ReviewBack} {
		t.Run(verdict, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			v.cfg.FollowUps = mocks.NewFollowUps(t) // nothing may be filed
			rec, id := v.rvRecord("both")
			v.settles(v.asked(rec), rec, verdict, reaction.ErrReplaced)
			stored := v.stores()
			v.leaves(rec, true)
			v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, v.theVerdict()).Return(nil).Once()
			v.comments.CommentService.EXPECT().SetReviewFollowUpTask(mock.Anything, v.theVerdict(), "", "").Return(nil).Once()

			args := v.verdict(id, verdict)
			args["session_id"], args["follow_ups"] = rvCodex, rvFinding("should", "a second case")
			text := v.serve().must("review_task", args)
			assert.Contains(t, text, "a newer commit replaced")
			assert.NotContains(t, text, `"follow_up_task"`)
			assert.Empty(t, stored.review.FollowUpTask)
		})
	}
}

// The follow-ups of a settled verdict are filed after it is settled, and the text of the
// stored review names their task. A filing that fails leaves the verdict.
func TestSettledReview_FilesItsFollowUpsAndNamesTheTask(t *testing.T) {
	for name, failed := range map[string]error{"filed": nil, "filing fails": errors.New("no task store")} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			files := mocks.NewFollowUps(t)
			v.cfg.FollowUps = files
			rec, id := v.rvRecord("both")
			rs := v.asked(rec)
			rs.EXPECT().Accept(mock.Anything, mock.Anything).RunAndReturn(rvAccept(false)).Once()
			settle := rs.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil).Once()
			stored := v.stores()
			v.leaves(rec, false)
			var body string
			// Under the id of the review comment, as the sweep files it, so that it is filed once.
			file := files.EXPECT().FileVerdict(mock.Anything, mock.Anything, mock.MatchedBy(func(id string) bool { return id == stored.id.Hex() }), rvSHA, mock.Anything).Return("WORK-9", failed).Once()
			mock.InOrder(settle, file)
			if failed == nil {
				v.comments.CommentService.EXPECT().SetReviewFollowUpTask(mock.Anything, v.theVerdict(), "WORK-9", mock.Anything).
					Run(func(_ context.Context, _ bson.ObjectID, _, b string) { body = b }).Return(nil).Once()
			}

			args := v.verdict(id, "ok")
			args["session_id"], args["follow_ups"] = rvCodex, rvFinding("should", "a second case")
			text := v.serve().must("review_task", args)
			require.NotNil(t, stored.review)
			if failed != nil {
				assert.Contains(t, text, "follow_ups were not filed")
				return
			}
			assert.Contains(t, text, `"follow_up_task":"WORK-9"`)
			assert.Contains(t, body, "Follow-ups in WORK-9")
		})
	}
}

// Nobody can say why the record does not wait: the back holds no newer commit, and whether
// its follow-ups make work is left to the sweep.
func TestUnreadReview_ABackIsMarkedLateAndNothingIsFiled(t *testing.T) {
	v := newRVRig(t)
	v.asCodex()
	v.cfg.FollowUps = mocks.NewFollowUps(t) // nothing may be filed
	rec, id := v.rvRecord("both")
	v.settles(v.asked(rec), rec, taskmodel.ReviewBack, reaction.ErrUnread)
	stored := v.stores()
	v.leaves(rec, true)
	v.comments.CommentService.EXPECT().ListByTask(mock.Anything, v.work.ID.Hex()).Return(nil, nil).Maybe()
	v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, v.theVerdict()).Return(nil).Once()

	args := v.verdict(id, taskmodel.ReviewBack)
	args["session_id"], args["follow_ups"] = rvCodex, rvFinding("should", "a second case")
	text := v.serve().must("review_task", args)
	assert.Contains(t, text, "could not be read")
	require.NotNil(t, stored.review)
	assert.NotEmpty(t, stored.review.Unfiled)
	require.NotNil(t, stored.review.UnfiledOf)
	assert.True(t, stored.review.UnfiledOf.RecordTakes, "the sweep asks the record for a late answer")
}
