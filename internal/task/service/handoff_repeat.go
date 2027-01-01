package service

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	eventmodel "iamhero.dev/internal/event/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/logctx"
)

// RefusingVerdict implements task.Handoffs.
func (s *HandoffService) RefusingVerdict(ctx context.Context, taskID string, in *task.ReviewStartInput) (*model.Comment, error) {
	sha := strings.ToLower(strings.TrimSpace(in.SHA))
	if !gitsha.Full(sha) {
		return nil, task.ErrHandoffSHA
	}
	t, err := s.find(ctx, taskID)
	if err != nil {
		return nil, err
	}
	return s.refusing(ctx, t, in, sha)
}

// refusing is the verdict of the commit itself, or the newest one of the task when that
// covers it: nobody would find anything new. A verdict that has only the first digits of
// its commit is left out: it may be about another one. Such a back, and one without a
// commit, still ends an ok before it, for the close as well: the commit may be read again.
func (s *HandoffService) refusing(ctx context.Context, t *model.Task, in *task.ReviewStartInput, sha string) (*model.Comment, error) {
	said, err := s.verdicts.FindReviewVerdicts(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return nil, err
	}
	if err = s.nameLastCommit(ctx, t, said); err != nil {
		return nil, err
	}
	if in.Again != "" && in.After.IsZero() && !in.OnlyUnread {
		return nil, nil //nolint:nilnil // whatever the verdicts say
	}
	// Without a brief any verdict about the commit ends the start, also one that refuses none.
	if in.OnlyUnread {
		if about := model.ReviewsOn(said, t, sha); len(about) > 0 {
			return about[len(about)-1], nil
		}
	}
	full := model.NamedInFull(said)
	last, err := ownVerdict(ctx, full, in, sha)
	if err == nil && last == nil {
		last, err = coveringVerdict(ctx, full, in)
	}
	if err != nil || last == nil {
		return nil, err
	}
	if last.Review.Accepts() && model.Ended(said, last, sha, commitOf(last)) {
		return nil, nil //nolint:nilnil // the ok does not count any more
	}
	return last, nil
}

// notReviewedYet refuses a review of a commit that has its verdict.
func (s *HandoffService) notReviewedYet(ctx context.Context, t *model.Task, in *task.ReviewStartInput, sha string) error {
	last, err := s.refusing(ctx, t, in, sha)
	if err != nil {
		return err
	}
	if in.OnlyUnread && last != nil {
		return task.ErrHandoffChanged // the verdict came after the start was judged
	}
	if in.Again != "" {
		if !in.After.IsZero() && (last == nil || last.ID != in.After) {
			return task.ErrHandoffChanged
		}
		return nil
	}
	if last == nil {
		return nil
	}
	at := commitOf(last)
	changed := ""
	if in.SpecChanged != nil {
		if changed, err = in.SpecChanged(ctx, last); err != nil {
			return err
		}
	}
	if changed != "" {
		return task.ErrAlreadyReviewed.Wrap(fmt.Errorf("%s has a verdict (%s) at %s from %s UTC, and the task changed after it: %s. "+
			"Start the review with again true and the reason \"the spec changed after the back\"; iamhero writes the brief. "+
			"Its ok merges a sent-back commit only when the session that sent it back or a person gives it; else push a new commit (an empty one will do).",
			t.Key, last.Review.Verdict, at[:min(8, len(at))], hourMinute(last.CreatedAt), changed))
	}
	if back, berr := s.standingBack(ctx, t, sha); berr != nil {
		return berr
	} else if back != nil && last.Review.Accepts() {
		return task.ErrAlreadyReviewed.Wrap(fmt.Errorf("%s has a verdict (%s) at %s from %s UTC, and a back of %s UTC still stands on the commit. "+
			"Only that reviewer or a person can take it back; else push a commit",
			t.Key, last.Review.Verdict, at[:min(8, len(at))], hourMinute(last.CreatedAt), hourMinute(back.CreatedAt)))
	}
	return task.ErrAlreadyReviewed.Wrap(fmt.Errorf("%s has a verdict (%s) at %s from %s UTC; nothing new to review. "+
		"The same commit is read again only for a measurement on production, or after a back when the task changed since: start it with again and a reason, a measurement also with a brief. "+
		"Its ok merges a sent-back commit only when the session that sent it back or a person gives it; else push a new commit (an empty one will do).",
		t.Key, last.Review.Verdict, at[:min(8, len(at))], hourMinute(last.CreatedAt)))
}

// ownVerdict is the verdict of the asked commit itself. It refuses whatever came at
// other commits and whatever the release says of this one; the release is asked
// only whether the commit takes no ok but that of Codex.
func ownVerdict(ctx context.Context, said []*model.Comment, in *task.ReviewStartInput, sha string) (*model.Comment, error) {
	own := model.OwnVerdict(said, sha, in.ByCodex, false)
	if own == nil || !in.ByCodex || in.CodexNeeded == nil {
		return own, nil
	}
	needed, after, err := in.CodexNeeded(ctx)
	if err != nil {
		return nil, err
	}
	if needed { // what the gates do not count is no reason to refuse
		return model.OwnCodexVerdict(said, sha, after), nil
	}
	return own, nil
}

// coveringVerdict is the newest verdict of the task when it speaks for the asked
// commit, which has no verdict itself, and the release needs no other. nil when not.
func coveringVerdict(ctx context.Context, said []*model.Comment, in *task.ReviewStartInput) (*model.Comment, error) {
	last := model.NewestCommitVerdict(said)
	if last == nil || in.Covers == nil {
		return nil, nil //nolint:nilnil // no verdict speaks for it
	}
	if covered, err := in.Covers(ctx, commitOf(last)); err != nil || !covered {
		return nil, err
	}
	if in.Lacking != nil {
		if lacking, err := in.Lacking(ctx); err != nil || lacking {
			return nil, err
		}
	}
	return last, nil
}

// commitOf is the commit that a verdict is about.
func commitOf(c *model.Comment) string { return cmp.Or(c.Review.SHA, c.Review.TakesBack) }

// nameLastCommit writes the commit of the last verdict on its comment when that is
// still missing: it is a second write after the end of the review, which may be
// under way or may have failed. said gets it too.
func (s *HandoffService) nameLastCommit(ctx context.Context, t *model.Task, said []*model.Comment) error {
	if t.VerdictCommit == nil || t.VerdictCommit.SHA == "" { // a report has none
		return nil
	}
	for _, c := range said {
		if c.ID != t.VerdictCommit.CommentID || c.Review == nil || c.Review.SHA != "" {
			continue
		}
		if err := s.verdicts.SetReviewSHA(ctx, c.ID, t.VerdictCommit.SHA); err != nil {
			return fmt.Errorf("name the commit of the last verdict: %w", err)
		}
		c.Review.SHA = t.VerdictCommit.SHA
		evt, err := eventmodel.NewEvent(ReviewNamed, t.TenantID, "handoff-service", commentEvent(c, nil))
		if err == nil {
			err = s.publisher.Publish(ctx, evt)
		}
		if err != nil {
			logctx.L(ctx, s.log).Warn("a named review is not announced", zap.Error(err), zap.String("commentID", c.ID.Hex()))
		}
	}
	return nil
}

// standingBack is the back that the newest ok on the commit does not answer, or nil.
func (s *HandoffService) standingBack(ctx context.Context, t *model.Task, sha string) (*model.Comment, error) {
	said, err := s.verdicts.FindReviewVerdicts(ctx, []bson.ObjectID{t.ID})
	if err != nil {
		return nil, err
	}
	return model.StandingBack(said, sha), nil
}
