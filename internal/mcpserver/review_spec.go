package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"unicode/utf8"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// specChange is what changed in the text of t since the back that refuses a review of
// this commit, nil when no back does or nothing changed.
func (s *Server) specChange(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput) (*taskmodel.SpecChange, error) {
	if !gitsha.Full(in.SHA) {
		return nil, nil //nolint:nilnil // StartReview refuses it with its reason
	}
	plain := *in
	plain.Again = ""
	last, err := s.cfg.Handoffs.RefusingVerdict(ctx, t.ID.Hex(), &plain)
	if err != nil {
		return nil, err
	}
	return s.changeSince(ctx, t, last)
}

// mayMeasure refuses a review that only measures unless the commit has its ok: the
// session looks for no findings, so its verdict must not be the first one on the code.
func (s *Server) mayMeasure(ctx context.Context, t *taskmodel.Task, in *task.ReviewStartInput, brief string) error {
	if in.Again == "" || brief == "" {
		return errx.Validation("measure_only goes with again, a reason and a brief: what to measure, from when to when, and which scenario it answers")
	}
	plain := *in
	plain.Again = ""
	last, err := s.cfg.Handoffs.RefusingVerdict(ctx, t.ID.Hex(), &plain)
	if err != nil {
		return err
	}
	if last == nil || last.Review == nil || !last.Review.Accepts() {
		return errx.Conflict("measure_only is for a commit whose newest verdict is an ok that counts, and this one has none: leave measure_only out, then the brief comes on top of the whole review")
	}
	// A measurement reads no code, so who sent the commit back must not answer with one.
	said, err := s.history(ctx, t)
	if err != nil {
		return err
	}
	if taskmodel.StandingBack(said, in.SHA) != nil {
		return errx.Conflict("a back on this commit still stands, and a measurement reads no code: push a fix, or get the ok of who sent it back")
	}
	return nil
}

// changeSince is what changed in the text of t since the verdict last, nil when that is
// no back or nothing did.
func (s *Server) changeSince(ctx context.Context, t *taskmodel.Task, last *taskmodel.Comment) (*taskmodel.SpecChange, error) {
	if last == nil || last.Review == nil || last.Review.Verdict != taskmodel.ReviewBack {
		return nil, nil //nolint:nilnil // it was not sent back
	}
	// That one has only what the refusal needs, not the points.
	said, err := s.cfg.Comments.ListByTask(ctx, t.ID.Hex())
	if err != nil {
		return nil, fmt.Errorf("the back of %s: %w", t.Key, err)
	}
	i := slices.IndexFunc(said, func(c *taskmodel.Comment) bool { return c.ID == last.ID })
	if i < 0 || said[i].Review == nil {
		return nil, nil //nolint:nilnil // deleted meanwhile
	}
	edits, err := s.cfg.Tasks.DescriptionHistory(ctx, t.ID.Hex())
	if err != nil {
		return nil, fmt.Errorf("edits of %s: %w", t.Key, err)
	}
	return taskmodel.SpecChangedAfter(said[i], t, edits), nil
}

// minSpecRoom is the least that the change needs beside a brief of the caller.
const minSpecRoom = 1200

// againBrief is what the reviewer of a commit with a verdict is told: what the caller
// wrote and, after a back, what changed in the text of the task since.
func againBrief(brief string, change *taskmodel.SpecChange, limit int) (string, error) {
	if change == nil {
		if brief == "" {
			return "", errx.Validation("again needs a brief: what to measure on production, from when to when, and which scenario it answers. " +
				"iamhero writes it only when the commit was sent back and a question was answered or the task was edited after that")
		}
		return brief, nil
	}
	if brief == "" {
		return change.Brief(limit), nil
	}
	room := limit - utf8.RuneCountInString(brief) - 2
	if room < minSpecRoom {
		return "", errx.Validation(fmt.Sprintf("the brief leaves no room for what changed in the task since the back: at most %d characters", limit-minSpecRoom-2))
	}
	return brief + "\n\n" + change.Brief(room), nil
}
