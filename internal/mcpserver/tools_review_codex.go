package mcpserver

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// askedReview finds the codex review a verdict answers: by the review_id its
// message gave, or, without an id, as the one this session was asked for on the
// task, also when that is over. nil = the verdict answers none, it is a review like any other.
// Another session with the id is refused: the id says what is answered, the
// session who may answer it. ctx acts as the reviewer.
func (s *Server) askedReview(ctx context.Context, t *taskmodel.Task, reviewID string) (*reaction.Request, error) {
	if s.cfg.Reactions == nil {
		return nil, nil //nolint:nilnil // no reviews here, none is answered
	}
	rs, err := s.cfg.Reactions.Requests(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	_, me, _ := strings.Cut(actor.FromContext(ctx, tenant.Get(ctx)).ID, "#")
	if reviewID = strings.TrimSpace(reviewID); reviewID == "" {
		if me == "" {
			return nil, nil //nolint:nilnil // a caller without a name was asked for nothing
		}
		q, several := reaction.RequestTo(rs, me)
		if several {
			return nil, errx.Validation("you were asked for more than one review of " + t.Key + ": pass the review_id of the message you answer. Nothing was stored")
		}
		return q, nil
	}
	q := reaction.RequestOf(rs, reviewID)
	if q != nil && q.Session != me {
		return nil, errx.Forbidden("this review was asked of session " + q.Session + ". If that is you, pass it as session_id. Nothing was stored")
	}
	return q, nil
}

// answerReview stores the verdict of a codex review. What follows from it is the
// review workflow's: this never moves the task, or an advisory back would.
// An advisory review adds no scenarios. named: the caller passed the review it answers.
func (s *Server) answerReview(ctx context.Context, t *taskmodel.Task, q *reaction.Request, r *taskmodel.Review, unknown string, named bool, have *taskmodel.Comment) (CommentOut, error) {
	if q.Open && r.ReviewerUnknown && r.Verdict == taskmodel.ReviewOK {
		return CommentOut{}, errx.Conflict("this ok cannot answer the review: " + unknown + ". Nothing was stored" + whyOK(r))
	}
	inTime, done := context.WithTimeout(ctx, reaction.AnswerTime) // so long nobody can cancel the review
	defer done()
	c, stands := have, ""
	if c == nil {
		r.StartedAt = q.AskedAt
		if err := followup.Resolve(ctx, t, r, s.cfg.Coverage, byHostedRun(ctx), s.cfg.Logger); err != nil {
			return CommentOut{}, err
		}
		var err error
		if q, err = s.cfg.Reactions.Accept(inTime, q); err != nil {
			return CommentOut{}, err
		}
		r.StartedAt = q.Record.CreatedAt
		if why := q.RecordOnly(); why != "" {
			return s.keepRecord(ctx, t, q, r, why)
		}
		if stands, err = s.okStands(inTime, t, r, q.Record.SHA, q.Record.ForRelease); err != nil {
			return CommentOut{}, err
		}
		r.Repo = q.Record.Repo
		r.UnfiledOf = &taskmodel.ReviewRun{Record: q.Record.ID, Run: q.ID, Late: !q.Open, RecordTakes: true} // for the sweep
		c, err = s.storeReview(taskmodel.WithReviewFiling(inTime, q.ID), t, r, q.Record.SHA, false)
		if errors.Is(err, task.ErrCommentExists) { // a second, different verdict of the run
			c, err = s.storeReview(inTime, t, r, q.Record.SHA, false)
		}
		if err != nil {
			return CommentOut{}, err
		}
	}
	out := CommentOut{Destinations: destinations(r), CommentID: c.ID.Hex(), Status: t.Status}
	// The round of t, which was read before the comment: the author can answer that
	// before the verdict is settled.
	q.Comment = c.ID
	err := s.cfg.Reactions.Settle(inTime, q, r, t.Round())
	if have != nil && errors.Is(err, reaction.ErrNotWaiting) {
		if !settledBy(q) {
			out.FollowUpTask, out.Note = r.FollowUpTask, "this verdict was stored already: nothing was written again"
			return out, nil
		}
		err = nil // the first post may have stopped after it settled: what follows is safe to repeat
	}
	// Only a verdict whose review was not retired meanwhile may create work: its points
	// are filed now that Settle has told, never before.
	unfiled := ""
	if mayFile(err) {
		if ferr := s.fileFollowUps(context.WithoutCancel(ctx), t, c, r, q.Record.SHA); ferr != nil {
			logctx.L(ctx, s.cfg.Logger).Warn("file the follow-ups of a settled review", zap.String("task", t.Key), zap.Error(ferr))
			unfiled = ". Its follow_ups were not filed (" + ferr.Error() + "): iamhero files them later"
			if r.FollowUpTask != "" { // the task exists, only the review does not name it
				unfiled = ". Its follow_ups are in " + r.FollowUpTask + ", which could not be written on the review (" + ferr.Error() + ")"
			}
		}
		out.FollowUpTask, out.Destinations = r.FollowUpTask, destinations(r)
	}
	if err == nil || errors.Is(err, reaction.ErrNotWaiting) {
		s.leaveReview(ctx, t, q.ID, c, r.Late || err != nil)
	}
	if errors.Is(err, reaction.ErrReplaced) {
		s.dropUnfiled(ctx, t, c, r)
		out.Note = s.replacedMeanwhile(ctx, t, c)
		return out, nil
	}
	if errors.Is(err, reaction.ErrNotWaiting) {
		sha := ""
		if named || errors.Is(err, reaction.ErrUnread) { // it may be replaced: it holds no newer commit
			sha = q.Record.SHA
		}
		out.Note = "review saved, nothing else was changed: " + s.whyNotTaken(ctx, t, err) + ". For a new review, pass the review_id it was started with" + s.lateBack(ctx, t, c, sha) + unfiled
		return out, nil
	}
	if err != nil {
		return CommentOut{}, err
	}
	s.countReview(context.WithoutCancel(ctx), t, q.AskedAt)
	out.Note = "this review is advice: the task stays where it is"
	if q.Record.Holds != tasktier.HoldsNone {
		out.Note = "what waited for this review goes on"
		if r.Verdict == taskmodel.ReviewBack {
			out.Note = "a task in review goes back to in_progress in a moment"
			if r.WaitsFor != nil {
				out.Note += cmp.Or(s.notHeld(ctx, t, r.WaitsFor), ", and then on hold: it waits for "+r.WaitsFor.Words())
			}
			if !r.Late && !taskmodel.IsClosed(t.Status) { // one set aside sends nothing back, and a closed task stays closed
				out.Note = joinNotes(out.Note, s.addScenarios(ctx, t.Key, testsOf(r.Points)))
			}
		}
	}
	if r.Late {
		out.Note = stands + unfiled
		return out, nil
	}
	s.nameCommit(ctx, t, c.ID, q.Record.SHA)
	unkept := s.keepAnswers(ctx, t, r, c.ID, q.Record.SHA)
	if left, _ := t.WorkMove(); r.Verdict == taskmodel.ReviewOK && left == taskmodel.StatusInProgress {
		if status, said := s.restoreReview(ctx, t); said != "" {
			out.Status, out.Note = status, said
		}
	}
	out.Note = joinNotes(out.Note+unkept+unfiled, stands, s.judgeAgain(ctx, t))
	return out, nil
}

// keepRecord stores the verdict of a review that somebody ended with end_review, or whose
// commit a newer one replaced; why says which. It is no verdict on the task: no follow-ups,
// no hold on the merge, and no word on an earlier ok.
func (s *Server) keepRecord(ctx context.Context, t *taskmodel.Task, q *reaction.Request, r *taskmodel.Review, why string) (CommentOut, error) {
	r.SetOver()
	r.Repo = q.Record.Repo
	c, err := s.storeReview(ctx, t, r, q.Record.SHA, false)
	if err != nil {
		return CommentOut{}, err
	}
	s.leaveReview(ctx, t, q.ID, c, true)
	return CommentOut{CommentID: c.ID.Hex(), Status: t.Status, Note: "review saved, nothing else was changed: " + why}, nil
}

// nameCommit writes on a settled verdict which commit it is about, so its ok
// counts for a release. Without it the verdict vouches for less, not for more.
func (s *Server) nameCommit(ctx context.Context, t *taskmodel.Task, comment bson.ObjectID, sha string) {
	if err := s.cfg.Comments.SetReviewSHA(context.WithoutCancel(ctx), comment, sha); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("review stored without its commit", zap.String("task", t.Key), zap.Error(err))
	}
}
