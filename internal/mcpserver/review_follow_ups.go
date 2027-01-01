package mcpserver

import (
	"context"
	"errors"
	"unicode/utf8"

	"go.uber.org/zap"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/followup"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// FollowUps writes findings about a task into the task that collects them and
// returns the key of that one.
type FollowUps interface {
	File(ctx context.Context, t *taskmodel.Task, sha string, points []taskmodel.ReviewPoint) (string, error)
	FileVerdict(ctx context.Context, t *taskmodel.Task, verdict, sha string, points []taskmodel.ReviewPoint) (string, error)
}

// storeReview stores a verdict on sha, filing its follow-ups first when fileNow, so a failure
// stores nothing. A codex review files them after it is settled: a replaced one makes no work.
// Any review may have them, so that a rare case neither sends the task back nor gets lost.
func (s *Server) storeReview(ctx context.Context, t *taskmodel.Task, r *taskmodel.Review, sha string, fileNow bool) (*taskmodel.Comment, error) {
	if err := followup.Resolve(ctx, t, r, s.cfg.Coverage, byHostedRun(ctx), s.cfg.Logger); err != nil {
		return nil, err
	}
	if len(r.FollowUps) > 0 && !r.Foreign { // one that was set aside is about the work of others
		if err := r.Normalize(); err != nil {
			return nil, errx.Validation(err.Error())
		}
		// The key of their task is not known yet, and it is part of the text.
		work := r.ToFile(0)
		budget := utf8.RuneCountInString(r.Markdown())
		if len(work) > 0 {
			budget += len(t.Key) + 4
			if len(work) < len(r.FollowUps) {
				budget += len(" (work, nits stay here)")
			}
		}
		if budget > taskmodel.MaxCommentBodyLength {
			return nil, errx.Validation("points and follow_ups are too long together: shorten them. Nothing was stored")
		}
		if len(work) > 0 {
			if s.cfg.FollowUps == nil {
				return nil, errx.Validation("follow_ups are not available on this server. Nothing was stored")
			}
			if fileNow {
				ctx = taskmodel.WithFilingID(ctx)
				var err error
				if r.FollowUpTask, err = s.cfg.FollowUps.File(followup.Protect(ctx, r), t, sha, work); err != nil {
					return nil, err
				}
				r.ApplyFiled(work)
			}
		}
	}
	r.MarkFiled(r.FollowUpTask)
	r.AskedSHA = sha
	r.Unfiled = nil
	if r.UnfiledOf != nil && !r.Foreign {
		r.Unfiled = r.ToFile(0)
	}
	if len(r.Unfiled) == 0 {
		r.UnfiledOf = nil
	}
	c, err := s.cfg.Comments.CreateReview(ctx, t.ID.Hex(), r)
	id := taskmodel.FilingID(ctx)
	if !errors.Is(err, task.ErrCommentExists) || !fileNow || id.IsZero() || t.ReviewHold == nil || id != t.ReviewHold.ID {
		return c, err
	}
	// The insert won but the caller may have lost the answer before ending the hold.
	comments, readErr := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if readErr != nil {
		return nil, readErr
	}
	return s.resumeSubmission(ctx, t, r, comments)
}

type findingDestination struct {
	Finding    int    `json:"finding" jsonschema:"one-based index in follow_ups"`
	TaskKey    string `json:"task_key"`
	Kind       string `json:"kind"`
	AgainAfter string `json:"again_after,omitempty"`
}

func destinations(r *taskmodel.Review) []findingDestination {
	var out []findingDestination
	for i, p := range r.FollowUps {
		if p.Destination == "" {
			continue
		}
		kind := "filed"
		if p.CoveredBy != "" {
			kind = "covered"
		}
		out = append(out, findingDestination{i + 1, p.Destination, kind, p.AgainAfter})
	}
	return out
}

// fileFollowUps files the follow-ups of the settled review c and names their task on it.
// The verdict stands when that fails: the sweep files the points later.
func (s *Server) fileFollowUps(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment, r *taskmodel.Review, sha string) error {
	if r.Foreign {
		return nil
	}
	work := r.ToFile(0) // nits stay in the review and make no task
	if len(work) == 0 {
		return nil
	}
	key, err := s.cfg.FollowUps.FileVerdict(followup.Protect(ctx, r), t, c.ID.Hex(), sha, work) // the sweep files under the same id
	if err != nil {
		return err
	}
	r.ApplyFiled(work)
	r.MarkFiled(key)
	return s.cfg.Comments.SetReviewFollowUpTask(taskmodel.WithFiledWork(ctx, work), c.ID, key, r.CommentMarkdown())
}

// mayFile: err of Settle leaves no doubt that the review was not replaced.
func mayFile(err error) bool {
	if errors.Is(err, reaction.ErrReplaced) || errors.Is(err, reaction.ErrUnread) {
		return false
	}
	return err == nil || errors.Is(err, reaction.ErrNotWaiting)
}

// dropUnfiled takes the follow-ups of a replaced review off the list of the sweep. When that
// fails the sweep reads the record, which says the same.
func (s *Server) dropUnfiled(ctx context.Context, t *taskmodel.Task, c *taskmodel.Comment, r *taskmodel.Review) {
	if r.UnfiledOf == nil {
		return
	}
	if err := s.cfg.Comments.SetReviewFollowUpTask(context.WithoutCancel(ctx), c.ID, "", ""); err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("follow-ups of a replaced review not dropped", zap.String("task", t.Key), zap.Error(err))
	}
}

// whyNotTaken is err for the reviewer. The cause of an ErrUnread is for the log alone.
func (s *Server) whyNotTaken(ctx context.Context, t *taskmodel.Task, err error) string {
	if !errors.Is(err, reaction.ErrUnread) {
		return err.Error()
	}
	logctx.L(ctx, s.cfg.Logger).Warn("review record not read after a refused verdict", zap.String("task", t.Key), zap.Error(err))
	return reaction.ErrUnread.Error()
}
