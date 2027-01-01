// Package service — cancel.go handles the built-in "cancelled" status and
// writes status changes (with their reason) to history and the audit log.
package service

import (
	"context"
	"strings"
	"unicode/utf8"

	"go.uber.org/zap"

	auditmodel "iamhero.dev/internal/audit/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// maxCancelReason bounds the reason so it fits a history line.
const maxCancelReason = 500

// applyCancel moves t to cancelled. A reason is required so the owner can
// later tell a dropped task from a forgotten one.
func applyCancel(t *model.Task, reason *string) error {
	if t.Status == model.StatusCancelled {
		return task.ErrAlreadyCancelled
	}
	if reason == nil {
		return task.ErrCancelReason
	}
	r := strings.TrimSpace(*reason)
	if r == "" || utf8.RuneCountInString(r) > maxCancelReason {
		return task.ErrCancelReason
	}
	t.Status, t.CancelReason = model.StatusCancelled, r
	return nil
}

// recordStatusChange appends the change to the embedded history (with the
// cancel reason when entering cancelled), syncs the denormalized
// lastStatusChangeAt used by stale queries, and writes the audit entry.
// note is the optional "why" a person typed when closing a task to done
// (e.g. why it was closed so quickly); it lands in the same Reason field.
func (s *TaskService) recordStatusChange(ctx context.Context, t *model.Task, oldStatus, tenantID, note string, auto bool) {
	now := utc.Now()
	// The actor (not the tenant) goes into history, so the timeline says
	// which agent or person moved the task (HERO-66).
	who := actor.FromContext(ctx, tenantID)
	ch := model.StatusChange{
		From: oldStatus, To: t.Status, ChangedAt: now,
		ChangedBy: who.ID, ActorType: string(who.Type), ActorName: who.Name,
	}
	switch t.Status {
	case model.StatusCancelled:
		asked := len(t.Questions)
		ch.Reason, ch.Questions = t.CancelReason, &asked
	case model.StatusDone, model.StatusSomeday:
		ch.Reason = doneNote(note)
	}
	if auto {
		// A step of a direct close: whatever the status, the explanation
		// is the reason, so each entry says why the flow was shortened.
		ch.Reason, ch.Auto = doneNote(note), true
	}
	t.StatusHistory = append(t.StatusHistory, ch)
	t.LastStatusChangeAt = &now
}

// auditStatusChange writes the cross-domain audit entry of a status change. It
// runs only after the task was stored: an entry for a move that was refused or
// failed to save would record something that did not happen.
func (s *TaskService) auditStatusChange(ctx context.Context, t *model.Task, oldStatus, tenantID string, changed bool) {
	if !changed {
		return
	}
	s.auditSvc.Insert(ctx, &auditmodel.Audit{
		From: oldStatus, To: t.Status,
		ObjectResource: "task", ObjectAction: auditmodel.ActionUpdate,
		UserID: tenantID, ObjectID: t.ID.Hex(),
	})
	s.auditPassedHold(ctx, t, tenantID)
}

// doneNote trims the optional done note and cuts it at maxCancelReason runes
// so a pasted wall of text cannot blow up the history line.
func doneNote(note string) string {
	r := []rune(strings.TrimSpace(note))
	if len(r) > maxCancelReason {
		r = r[:maxCancelReason]
	}
	return string(r)
}

// clearStaleOnChange clears the stale flag when a status change occurs on a
// stale task: the move shows the task is being worked on.
func (s *TaskService) clearStaleOnChange(ctx context.Context, t *model.Task, statusChanged bool) {
	if !statusChanged || !t.IsStale() {
		return
	}
	if err := s.storage.ClearStale(ctx, t.ID); err != nil {
		logctx.L(ctx, s.log).Warn("clear stale flag failed", zap.Error(err), zap.String("key", t.Key))
	}
}
