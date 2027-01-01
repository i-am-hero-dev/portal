package service

import (
	"context"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// DescriptionHistory lists the edits of a task's description, newest first. The task
// service has it; Runs looks for it on its Tasks, and without it gives no notice.
type DescriptionHistory interface {
	DescriptionHistory(ctx context.Context, taskID string) ([]*taskmodel.DescriptionChange, error)
}

// freshCommitReview builds the text of a commit review again from t, the task as the
// lease or the relaunch read it: a review that waited in the queue then judges the
// description in force, not the one of its start. Only the run that is handed out
// changes, as for the review of a pull request. Decisions and readings keep theirs:
// a reading is bound to the hash of the text it got.
// It is built before the lease is taken: when a read fails the run stays queued, and a
// relaunch fails, so that no notice ever stands above a text it is not about. ok false: the
// run keeps its text.
func (s *Runs) freshCommitReview(ctx context.Context, r *model.Run, t *taskmodel.Task) (data string, ok bool, err error) {
	c := r.CommitReview
	if c == nil || !c.Fresh || !c.Decision.IsZero() || !c.Reading.IsZero() {
		return "", false, nil
	}
	notice := ""
	if !c.BackAt.IsZero() {
		if notice, t, err = s.descriptionNotice(ctx, t, c.BackAt); err != nil {
			return "", false, err
		}
	}
	// The notice goes above the line "Description": text below it is the task's own and
	// may not claim to be the hub's.
	head, _ := strings.CutSuffix(c.Tail, descriptionLine)
	if notice != "" {
		head += "\n" + strings.TrimSuffix(notice, "\n")
	}
	return c.Context + removedText(t) + head + descriptionLine + taskText(t), true, nil
}

// descriptionLine ends the hub's part of the task data (decidedText).
const descriptionLine = "\nDescription\n"

// descriptionNotice tells the reviewer that the description was edited after the
// review that gave the back started. Only an entry of the history counts, never
// updatedAt, which every status change moves. An empty history gives no notice. When the
// newest entry does not name the text in force (its entry was never stored), the notice
// says that the text was edited at a time not known, unless every recorded edit is older
// than the review that gave the back; the text that follows is the current one anyway.
func (s *Runs) descriptionNotice(ctx context.Context, t *taskmodel.Task, since time.Time) (string, *taskmodel.Task, error) {
	h, ok := s.cfg.Tasks.(DescriptionHistory)
	if !ok {
		return "", t, nil
	}
	// The task is read before its history, and the history is written after the edit: an
	// edit in between is in the history but not in t, or in t but not yet in the history.
	// So the history is read again after each read of the task, until both name the same
	// text. Edits that keep coming, or an entry that was never stored, leave it unknown
	// when the text was edited; the text is the one in force anyway.
	var last *taskmodel.DescriptionChange
	for try := 0; ; try++ {
		changes, err := h.DescriptionHistory(ctx, t.ID.Hex())
		if err != nil {
			logctx.L(ctx, s.cfg.Log).Warn("read the description history for a review", zap.String("task", t.Key), zap.Error(err))
			return descriptionUnknown, t, nil
		}
		last = newestChange(changes)
		if last == nil || last.Current == t.Description {
			break
		}
		if try == descriptionTries-1 {
			if !last.ChangedAt.After(since) {
				// Every recorded edit is older than the review that gave the back: the
				// text the reviewer had is the one that is not recorded, so no notice.
				return "", t, nil
			}
			return descriptionUnclear, t, nil
		}
		if t, err = s.cfg.Tasks.GetByID(ctx, t.ID.Hex()); err != nil {
			return "", nil, fmt.Errorf("read the task again for its review: %w", err)
		}
	}
	if last == nil || !last.ChangedAt.After(since) {
		return "", t, nil
	}
	return "The description was edited after the start of the review that gave the earlier \"back\", last at " +
		last.ChangedAt.UTC().Format(time.RFC3339) + ". The text below is the one in force: check each earlier point against it.\n\n", t, nil
}

const descriptionUnknown = "It is not known whether the description was edited after the earlier \"back\": its history could not be read. The text below is the one in force.\n\n"

const descriptionUnclear = "The description was edited, but when is not known: its history does not name the text below. The text below is the one in force: check each earlier point against it.\n\n"

// descriptionTries bounds the reads of the history for one brief while edits keep coming.
const descriptionTries = 3

func newestChange(changes []*taskmodel.DescriptionChange) (last *taskmodel.DescriptionChange) {
	for _, ch := range changes {
		if last == nil || ch.ChangedAt.After(last.ChangedAt) {
			last = ch
		}
	}
	return last
}
