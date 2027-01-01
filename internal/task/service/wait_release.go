package service

import (
	"context"
	"errors"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// waitReleases is the storage's side of ReleaseWait.
type waitReleases interface {
	ReleaseWait(ctx context.Context, seen *model.Task, r *model.WaitRelease, ch *model.StatusChange, ev *model.ClaimEvent) error
}

// ReleaseWait ends the claim of seen, which waits and which the session holds, and moves the task to todo. When the
// task or its claim changed since seen was read it answers task.ErrTaskChanged and
// nothing is written. The rest of the release is on the task: see model.WaitRelease.
func (s *TaskService) ReleaseWait(ctx context.Context, seen *model.Task, sessionID string) error {
	st, ok := s.storage.(waitReleases)
	if !ok {
		return errors.New("task storage cannot release a waiting claim")
	}
	proj, err := s.projectStorage.FindByID(ctx, seen.ProjectID)
	if err != nil {
		return fmt.Errorf("load the project of a waiting claim: %w", err)
	}
	if wf := proj.Settings.StatusWorkflow; wf != nil && !wf.HasStatus(model.StatusTodo) {
		return task.ErrInvalidStatus
	}
	tenantID := tenant.MustGet(ctx)
	who := actor.FromContext(ctx, tenantID)
	ch := &model.StatusChange{From: seen.Status, To: model.StatusTodo, ChangedBy: who.ID, ActorType: string(who.Type), ActorName: who.Name, Reason: "its claim only waited"}
	ev := &model.ClaimEvent{
		Action: model.ClaimActionReleased, ByID: who.ID, ByType: string(who.Type), ByName: who.Name,
		Holder: seen.Claim.HolderName(), HolderID: seen.Claim.ActorID,
	}
	if err = st.ReleaseWait(ctx, seen, model.NewWaitRelease(seen.Claim, sessionID), ch, ev); err != nil {
		return err
	}
	logctx.L(ctx, s.log).Info("claim released: it only waited", zap.String("key", seen.Key), zap.String("holder", seen.Claim.ActorID), zap.Time("since", seen.Claim.Waits.At))
	t, err := s.storage.FindByID(ctx, seen.ID)
	if err != nil {
		return fmt.Errorf("read a released task: %w", err)
	}
	s.auditStatusChange(ctx, t, seen.Status, tenantID, true)
	return nil
}

// AnnounceWaitRelease tells the open pages, the webhooks, the hold rules, the
// orchestrator and the old holder, unless that has the task again. It may run again for
// the same release.
func (s *TaskService) AnnounceWaitRelease(ctx context.Context, id bson.ObjectID, r *model.WaitRelease) error {
	t, err := s.storage.FindByID(ctx, id)
	if err != nil {
		return fmt.Errorf("read a released task: %w", err)
	}
	tenantID := tenant.MustGet(ctx)
	s.publishEvent(ctx, "task.updated", tenantID, t, "head", "history", "activity", "review", "report")
	s.publishEvent(ctx, "task.released", tenantID, t)
	if s.watcher == nil || t.Claim.ActiveAt(utc.Now()) && actor.MayHold(t.Claim.ActorID, r.HolderID) {
		return nil
	}
	tell, ok := s.watcher.(task.ReleaseNotices)
	if !ok {
		return errors.New("the watcher of tasks cannot tell a holder that its claim was released")
	}
	return tell.ClaimReleased(ctx, r.ID, r.SessionID, r.Notice(t.Key))
}
