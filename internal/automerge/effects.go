package automerge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// maxReasonRunes bounds a reason taken from GitHub's own error text.
const maxReasonRunes = 300

// maxTitleRunes bounds the squash commit title taken from the task title.
const maxTitleRunes = 120

// settle acts on a decision that is not a merge. Silent actions (ignore,
// wait) return at once. A block or a failure is recorded and commented once
// per (PR, head sha, reason): the next check run of the same head, which
// reaches the same verdict, adds nothing.
func (a *Activity) settle(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, d Decision) (Result, error) {
	res := Result{Action: d.Action, Reason: d.Reason}
	if d.Action == ActionWait && strings.HasPrefix(d.Reason, tasktier.WaitPrefix) {
		return res, a.sayWaiting(ctx, in, t, d.Reason)
	}
	if d.Action != ActionBlock && d.Action != ActionFail {
		return res, nil
	}
	outcome := model.AutoMergeNotMerged
	if d.Action == ActionFail {
		outcome = model.AutoMergeCheckFailed
	}
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); e != nil && (e.Outcome == model.AutoMergeMerged || e.Outcome == model.AutoMergeMerging) {
		return res, nil // the merge is under way or done
	}
	body := fmt.Sprintf("PR #%d not merged: %s", in.PR, d.Reason)
	moved := false
	if d.Action == ActionFail && t.Status == taskmodel.StatusReview {
		moved = a.move(ctx, t, taskmodel.StatusInProgress)
		if moved {
			body += ". The task is back in progress: fix the check on the PR branch."
		}
	}
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: outcome, Reason: d.Reason, At: a.now()}
	if err := a.sayOnce(ctx, t, &entry, body); err != nil {
		return Result{}, err
	}
	a.Log.Info("automerge: not merged", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.String("reason", d.Reason), zap.Bool("movedBack", moved))
	return res, nil
}

// sayWaiting comments once that the PR waits for another PR of the task, and
// records it as waiting so the PR is judged again when that one is settled.
func (a *Activity) sayWaiting(ctx context.Context, in Input, t *taskmodel.Task, reason string) error {
	entry := model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeWaiting, Reason: reason, At: a.now()}
	return a.sayOnce(ctx, t, &entry, fmt.Sprintf("PR #%d not merged yet: %s", in.PR, reason))
}

// sayOnce comments once per (PR, head sha, outcome, reason) and records the
// entry. The key is reserved atomically before the comment, so two runs at
// once (a PR's own workflow and a wake-up from another PR) cannot both
// comment, and a head that goes A, B, A does not repeat the comment for A.
// A failed comment gives back only its own reservation, so a retry says it.
// The entry is written afterwards from a fresh read of the record, so
// nothing this run did not write is put back or taken away; a lost entry
// costs a line on the Review page, never a duplicate comment.
func (a *Activity) sayOnce(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge, body string) error {
	key := sayKey(entry)
	reserved, err := a.Said.Reserve(ctx, t.ID, key)
	if err != nil {
		return fmt.Errorf("reserve comment on %s: %w", t.Key, err)
	}
	if reserved {
		if cerr := a.Tasks.Comment(ctx, t.ID, body); cerr != nil {
			if rerr := a.Said.Release(ctx, t.ID, key); rerr != nil {
				a.Log.Warn("automerge: give back the comment key", zap.Error(rerr))
			}
			return fmt.Errorf("comment on %s: %w", t.Key, cerr)
		}
	}
	rec, err := a.record(ctx, t)
	if err != nil {
		return err
	}
	if e := rec.FindAutoMerge(entry.Repo, entry.Number, entry.SHA); e != nil && e.Outcome == model.AutoMergeMerged {
		return nil // the merge finished meanwhile: its entry stays
	}
	rec.SetAutoMerge(*entry)
	if err := a.Records.Save(ctx, rec); err != nil {
		return fmt.Errorf("save delivery of %s: %w", t.Key, err)
	}
	return nil
}

// sayKey names one comment: the whole entry but its time.
func sayKey(e *model.AutoMerge) string {
	sum := sha256.Sum256([]byte(fmt.Sprintf("%s|%d|%s|%s|%s", e.Repo, e.Number, e.SHA, e.Outcome, e.Reason)))
	return hex.EncodeToString(sum[:])
}

// merge writes the "merging" record, calls GitHub's squash merge and
// finishes. A refusal is a verdict (recorded as not merged); any other error
// is returned so Temporal retries, and the retry finds the record.
func (a *Activity) merge(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, rec *model.Delivery, d Decision) (Result, error) {
	if e := rec.FindAutoMerge(in.Repo, in.PR, in.SHA); e != nil && e.Outcome == model.AutoMergeMerged {
		return Result{Action: ActionIgnore, Reason: "already merged by auto-merge"}, nil
	}
	rec.SetAutoMerge(model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeMerging, Checks: d.Passed, At: a.now()})
	if err := a.Records.Save(ctx, rec); err != nil {
		return Result{}, fmt.Errorf("save delivery of %s: %w", t.Key, err)
	}
	err := repo.Merge(ctx, in.PR, in.SHA, squashTitle(t, in.PR))
	if errors.Is(err, ErrMergeRefused) {
		rec.AutoMerges = withoutEntry(rec.AutoMerges, in.Repo, in.PR, in.SHA) // let settle write the verdict
		return a.settle(ctx, in, t, rec, Decision{Action: ActionBlock, Reason: truncate(err.Error(), maxReasonRunes)})
	}
	if err != nil {
		return Result{}, fmt.Errorf("merge PR #%d: %w", in.PR, err)
	}
	return Result{Action: ActionMerge}, a.finishMerged(ctx, in, t, rec, d.Passed)
}

// finishMerged records the merge, tells the task and hands it to the owner:
// after a merge the task goes to review, never to done.
func (a *Activity) finishMerged(ctx context.Context, in Input, t *taskmodel.Task, rec *model.Delivery, passed int) error {
	rec.SetAutoMerge(model.AutoMerge{Repo: in.Repo, Number: in.PR, SHA: in.SHA, Outcome: model.AutoMergeMerged, Checks: passed, At: a.now()})
	if err := a.Records.Save(ctx, rec); err != nil {
		return fmt.Errorf("save delivery of %s: %w", t.Key, err)
	}
	if t.Status == taskmodel.StatusInProgress {
		a.move(ctx, t, taskmodel.StatusReview)
	}
	body := fmt.Sprintf("auto-merged PR #%d after %d checks passed", in.PR, passed)
	if err := a.Tasks.Comment(ctx, t.ID, body); err != nil {
		return fmt.Errorf("comment on %s: %w", t.Key, err)
	}
	a.Log.Info("automerge: merged", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Int("checks", passed))
	return nil
}

// move changes the task status; a task that cannot take it (the project's
// workflow forbids the step) stays where it is, and the comment still tells
// the owner. It reports whether the task moved.
func (a *Activity) move(ctx context.Context, t *taskmodel.Task, status string) bool {
	if err := a.Tasks.MoveStatus(ctx, t.ID, status); err != nil {
		a.Log.Warn("automerge: could not move the task", zap.String("task", t.Key), zap.String("to", status), zap.Error(err))
		return false
	}
	return true
}

// squashTitle is the merge commit title: the task key and title, with the
// PR number the way GitHub's own squash title has it.
func squashTitle(t *taskmodel.Task, pr int) string {
	title := strings.Join(strings.Fields(t.Title), " ")
	if r := []rune(title); len(r) > maxTitleRunes {
		title = string(r[:maxTitleRunes])
	}
	return fmt.Sprintf("%s: %s (#%d)", t.Key, title, pr)
}

// withoutEntry drops the entry of (repo, number, sha).
func withoutEntry(all []model.AutoMerge, repo string, number int, sha string) []model.AutoMerge {
	out := all[:0:0]
	for _, e := range all {
		if e.Repo != repo || e.Number != number || e.SHA != sha {
			out = append(out, e)
		}
	}
	return out
}

// truncate cuts s to n runes.
func truncate(s string, n int) string {
	if r := []rune(s); len(r) > n {
		return string(r[:n]) + "..."
	}
	return s
}
