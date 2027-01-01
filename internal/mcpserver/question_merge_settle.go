package mcpserver

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// settleTimeout bounds the second look, which goes on when the caller is gone.
const settleTimeout = 20 * time.Second

// settleAsked looks again once stored: a merge, push or back may have come since the check.
// A merged asked[i] ends added[i]; one not ready, closed, gone or not checkable withdraws it.
// added then says how each stands, and note names those that the owner is not asked.
func (s *Server) settleAsked(ctx context.Context, t *taskmodel.Task, asked []*taskmodel.PullRef, added []taskmodel.Question) (note string, err error) {
	desk, ok := s.cfg.Tasks.(task.MergeQuestions)
	if !ok || !slices.ContainsFunc(asked, func(p *taskmodel.PullRef) bool { return p != nil }) {
		return "", nil
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), settleTimeout)
	defer cancel()
	rec, readErr := s.deliveryOf(ctx, t.ID)
	var merged []task.MergedPull
	var stale, why []string
	for i, p := range asked {
		if p == nil || i >= len(added) {
			continue
		}
		var pr *deliverymodel.PR
		if readErr == nil {
			pr = rec.FindPR(p.Repo, p.Number)
		}
		var not string
		switch {
		case readErr != nil:
			not = "it could not be checked again, ask once more"
		case pr == nil:
			not = "it is no pull request of the task any more"
		case pr.State == deliverymodel.PRMerged:
			merged = append(merged, task.MergedPull{PullRef: *p, SHA: pr.MergeSHA})
		case pr.State == deliverymodel.PROpen && pr.HeadSHA != p.Head:
			not = "it has another head than the one that was found ready, ask once more"
		case pr.State == deliverymodel.PROpen:
			if not, err = s.notReady(ctx, t, rec, pr); err != nil {
				logctx.L(ctx, s.cfg.Logger).Warn("merge question not checked again", zap.String("key", t.Key), zap.Error(err))
				not = "it could not be checked again, ask once more"
			}
		default:
			not = "it was closed without a merge"
		}
		if not != "" {
			stale, why = append(stale, added[i].ID), append(why, p.String()+": "+not)
		}
	}
	if len(merged) > 0 {
		if err = desk.EndMergeQuestions(ctx, t.ID, merged); err != nil { // the daily look ends it
			logctx.L(ctx, s.cfg.Logger).Warn("question of a merged pull request not ended", zap.String("key", t.Key), zap.Error(err))
		}
	}
	said := strings.Join(why, "; ")
	if len(stale) > 0 {
		if err = desk.WithdrawMergeQuestions(ctx, t.ID, stale, said); err != nil {
			return "", fmt.Errorf("%s of %s is stored but its pull request is not ready, and it was not withdrawn: %w", strings.Join(stale, ", "), t.Key, err)
		}
	}
	return s.outcomes(ctx, t, added, stale, said), nil
}

// outcomes reads the questions again into added and names those that wait for nobody: an
// owner's answer or a merge may have come before the withdrawal.
func (s *Server) outcomes(ctx context.Context, t *taskmodel.Task, added []taskmodel.Question, stale []string, why string) string {
	fresh, err := s.cfg.Tasks.GetByKey(ctx, t.Key)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("stored questions not read again", zap.String("key", t.Key), zap.Error(err))
		if len(stale) > 0 {
			return "withdrawn, the pull request changed while it was asked: " + strings.Join(stale, ", ") + " (" + why + "). Read how the others stand with get_task. "
		}
		return "not known how the questions stand, read them with get_task. "
	}
	var withdrawn, merged, answered []string
	for i := range added {
		q := fresh.Question(added[i].ID)
		if q == nil {
			continue
		}
		wasOpen := added[i].Open()
		added[i] = *q
		switch {
		case !wasOpen || q.Open():
		case q.AnsweredWith != taskmodel.AnswerMoot:
			answered = append(answered, q.ID)
		case strings.HasPrefix(q.Answer, "Withdrawn: "):
			withdrawn = append(withdrawn, q.ID)
		case strings.HasPrefix(q.Answer, "Pull request "):
			merged = append(merged, q.ID)
		default:
			answered = append(answered, q.ID)
		}
	}
	var note string
	if len(withdrawn) > 0 {
		note = "withdrawn, the pull request changed while it was asked: " + strings.Join(withdrawn, ", ") + " (" + why + "). "
	}
	if len(merged) > 0 {
		note += "ended, the pull request is merged: " + strings.Join(merged, ", ") + ". "
	}
	if len(answered) > 0 {
		note += "answered already, read it with get_task: " + strings.Join(answered, ", ") + ". "
	}
	if note != "" {
		note += "Do not ask the others again. "
	}
	return note
}
