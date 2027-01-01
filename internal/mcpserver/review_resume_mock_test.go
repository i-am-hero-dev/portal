package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	tm "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func interruptedPost(v *rvRig, id string) {
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).RunAndReturn(func(ctx context.Context, _ string, r *tm.Review) (*tm.Comment, error) {
		c := &tm.Comment{ID: tm.FilingID(ctx), TaskID: v.work.ID, AuthorID: actor.FromContext(ctx, "").ID, Review: r, Type: tm.CommentReview}
		v.stored.id = c.ID
		v.said = append(v.said, c)
		return c, nil
	}).Once()
	v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, v.theVerdict()).Return(errors.New("interrupted")).Once()
}

func TestResumeChangedVerdict(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	interruptedPost(v, id)
	v.cfg.FollowUps = mocks.NewFollowUps(t)
	v.serve()
	v.must("review_task", v.verdict(id, "ok"))
	require.Contains(t, v.refused("review_task", v.verdict(id, "back")), "stored verdict is ok")
	more := v.verdict(id, "ok")
	more["follow_ups"] = rvFinding("should", "added")
	require.Contains(t, v.refused("review_task", more), "stored verdict is ok")
}

func TestResumeNewProcess(t *testing.T) {
	for _, former := range []string{"tok-work#7-200-6", "tok-work"} {
		t.Run(former, func(t *testing.T) {
			v := newRVRig(t)
			v.sessions(eventmodel.SessionRow{Session: eventmodel.Session{SessionID: "resumed", MCPCallers: []string{former, v.caller.ID}}})
			id := v.held(rvSHA)
			interruptedPost(v, id)
			v.answered(id, rvSHA)
			v.serve()
			args := v.verdict(id, "ok")
			v.must("review_task", args)
			v.said[0].AuthorID = former
			v.must("review_task", args)
			require.Len(t, v.said, 1)
		})
	}
}

func TestResumeSecondBack(t *testing.T) {
	for _, won := range []bool{false, true} {
		t.Run(map[bool]string{false: "interrupted", true: "already answered"}[won], func(t *testing.T) {
			v := newRVRig(t)
			id := v.held(rvSHA)
			v.cfg.FollowUps = mocks.NewFollowUps(t)
			v.said = []*tm.Comment{{Type: tm.CommentReview, Review: &tm.Review{Verdict: "back", SHA: rrOther}}, {Type: tm.CommentReport, Report: &tm.Report{Commits: []tm.CommitRef{{SHA: rrSHA}}}}}
			interruptedPost(v, id)
			if won {
				v.handoffs.EXPECT().AnswerReview(mock.Anything, v.work.ID.Hex(), id, v.theVerdict()).Return(task.ErrReviewNotCurrent).Once()
			} else {
				v.answered(id, rvSHA)
				v.sentBack()
			}
			v.serve()
			args := v.verdict(id, "back")
			v.must("review_task", args)
			c := v.said[2]
			require.Equal(t, 2, c.Review.Round)
			if won {
				v.work.VerdictCommit = &tm.VerdictCommit{ReviewID: c.ID, CommentID: c.ID, SHA: rvSHA}
			}
			v.must("review_task", args)
			require.False(t, c.Review.Late)
			require.Len(t, c.Review.Points, 1)
			require.Empty(t, c.Review.FollowUps)
		})
	}
}

func TestResumeConcurrentInsert(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).RunAndReturn(func(ctx context.Context, _ string, r *tm.Review) (*tm.Comment, error) {
		c := &tm.Comment{ID: tm.FilingID(ctx), TaskID: v.work.ID, AuthorID: actor.FromContext(ctx, "").ID, Review: r, Type: tm.CommentReview}
		v.stored.id = c.ID
		v.said = append(v.said, c)
		return nil, task.ErrCommentExists
	}).Once()
	v.answered(id, rvSHA)
	v.serve()
	v.must("review_task", v.verdict(id, "ok"))
	require.Len(t, v.said, 1)
}

func TestResumeReviewerIdentity(t *testing.T) {
	for _, named := range []bool{true, false} {
		t.Run(map[bool]string{true: "named then anonymous", false: "anonymous then named"}[named], func(t *testing.T) {
			v := newRVRig(t)
			v.asCodex()
			id := v.held(rvSHA)
			interruptedPost(v, id)
			v.serve()
			args := v.verdict(id, "ok")
			if named {
				args["session_id"] = rvCodex
			}
			v.must("review_task", args)
			require.Equal(t, !named, v.said[0].Review.ReviewerUnknown)
			if named {
				delete(args, "session_id")
			} else {
				args["session_id"] = rvCodex
			}
			msg := v.refused("review_task", args)
			if !named {
				require.Contains(t, msg, "stored ok does not count")
			}
			for _, word := range []string{"session_id", "end_review", "start_review"} {
				require.Contains(t, msg, word)
			}
			require.Len(t, v.said, 1)
		})
	}
}

func TestResumeDeletedComment(t *testing.T) {
	v := newRVRig(t)
	id := v.held(rvSHA)
	v.comments.CommentService.EXPECT().CreateReview(mock.Anything, v.work.ID.Hex(), mock.Anything).Return(nil, task.ErrCommentExists).Once()
	v.serve()
	msg := v.refused("review_task", v.verdict(id, "ok"))
	require.Contains(t, msg, "end_review")
	require.Contains(t, msg, "start_review")
}
