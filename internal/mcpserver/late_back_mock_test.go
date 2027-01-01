package mcpserver_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/utc"
)

const rvHoldsNoCommit = "It names no commit"

// rvJudged serves the rig with a merge gate that is to judge the pull request n times.
func rvJudged(v *rvRig, n int) {
	m := mocks.NewMerges(v.t)
	if n > 0 {
		m.EXPECT().Task(mock.Anything, v.work.ID).Return(nil).Times(n)
	}
	v.serve(func(s *mcpserver.Server) { s.WithMerges(m) })
}

// rvReplaced gives WORK-1 a review of sha that another one replaced, and returns its id.
func rvReplaced(v *rvRig, sha string) string {
	id := v.held(sha)
	v.work.StartedReviews = []taskmodel.StartedReview{{ID: v.work.ReviewHold.ID, SHA: sha}}
	v.held(rvSHA)
	return id
}

func rvOK(author, sha string) *taskmodel.Comment {
	return &taskmodel.Comment{AuthorID: author, CreatedAt: utc.Now(), Review: &taskmodel.Review{Verdict: taskmodel.ReviewOK, SHA: sha}}
}

// The late back of a replaced review holds no merge; of a reviewer who gave an ok on the
// commit of that review it takes that word back, and only that one.
func TestReviewTask_ALateBackAndTheReviewersEarlierOK(t *testing.T) {
	first, second := strings.Repeat("a", 40), strings.Repeat("b", 40)
	const me = "tok-work#7-200-6"
	for name, c := range map[string]struct {
		accepted, ended string
		takesBack       bool
	}{
		"no ok of its own":                 {"", first, false},
		"three commits":                    {first, second, false},
		"the ok was on the head":           {rvSHA, second, false},
		"two reviews of an earlier commit": {first, first, true},
		"two reviews of one commit":        {rvSHA, rvSHA, true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.caller.ID = me
			if c.accepted != "" {
				v.said = []*taskmodel.Comment{rvOK(me, c.accepted)}
			}
			id := rvReplaced(v, c.ended)
			// The stored comment is what the tool reads the author of the earlier ok from.
			v.stores()
			v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
			if c.takesBack {
				v.comments.CommentService.EXPECT().SetReviewTakesBack(mock.Anything, mock.Anything, c.ended).Return(nil).Once()
			} else {
				v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, mock.Anything).Return(nil).Once()
			}
			rvJudged(v, 1)
			text := v.must("review_task", v.verdict(id, "back"))
			assert.Contains(t, text, "the task was not changed")
			assert.Equal(t, c.takesBack, strings.Contains(text, "It takes your ok on "+c.ended[:8]+" back"), text)
			assert.NotContains(t, text, rvHoldsNoCommit)
		})
	}
}

// A back that may be a new finding is left unmarked, so it holds the merge.
func TestReviewTask_ABackThatMayBeNewHoldsTheMerge(t *testing.T) {
	for name, c := range map[string]struct {
		caller, id string
		says       bool
	}{
		"it answers no review":             {caller: "tok-work#7-900-9"},
		"an id that was no review of it":   {caller: "tok-work#7-900-9", id: bson.NewObjectID().Hex(), says: true},
		"a session that did not say which": {caller: "tok", id: "replaced", says: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.caller.ID = c.caller
			id := c.id
			if id == "replaced" {
				id = rvReplaced(v, rvSHA)
			}
			v.stores()
			if id != "" {
				v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, mock.Anything).Return(task.ErrReviewNotCurrent).Once()
				rvJudged(v, 0)
			} else {
				v.sentBack()
				rvJudged(v, 1)
			}
			text := v.must("review_task", v.verdict(id, "back"))
			assert.Equal(t, c.says, strings.Contains(text, "waits for another ok"), text)
		})
	}
}

// An asked review that is over takes no second verdict. Its late back is marked only
// when it names the review; after the reviewer's own ok it takes that ok back.
func TestReviewTask_ABackOfAnAskedReviewThatIsOver(t *testing.T) {
	const me = "tok-codex#" + rvCodex
	for name, c := range map[string]struct {
		ownOK, named, holds bool
	}{
		"after its own ok":              {ownOK: true, named: true},
		"after its own back":            {named: true},
		"after its back, without an id": {holds: true},
	} {
		t.Run(name, func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			if c.ownOK {
				v.said = []*taskmodel.Comment{rvOK(me, rvSHA)}
			}
			rec, id := v.rvRecord(tasktier.HoldsNone)
			v.settles(v.asked(rec), rec, "back", reaction.ErrNotWaiting)
			v.stores()
			v.leaves(rec, true)
			switch {
			case c.ownOK:
				v.comments.CommentService.EXPECT().SetReviewTakesBack(mock.Anything, mock.Anything, rvSHA).Return(nil).Once()
			case !c.holds:
				v.comments.CommentService.EXPECT().SetReviewLate(mock.Anything, mock.Anything).Return(nil).Once()
			}
			v.serve()
			args := v.verdict("", "back")
			args["session_id"] = rvCodex
			if c.named {
				args["review_id"] = id
			}
			text := v.must("review_task", args)
			assert.Contains(t, text, "nothing else was changed")
			assert.Equal(t, c.holds, strings.Contains(text, rvHoldsNoCommit), text)
			assert.Equal(t, c.ownOK, strings.Contains(text, "It takes your ok"), text)
		})
	}
}
