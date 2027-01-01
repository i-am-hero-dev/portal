package service

import (
	"context"
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/utc"
)

// SetCreateHook installs the hook called when a task is created.
func (s *TaskService) SetCreateHook(h task.CreateHook) { s.createHook = h }

// AddCreateHook adds a hook next to the one already installed: the tier
// prediction and the PRD review both start work from a new task.
func (s *TaskService) AddCreateHook(h task.CreateHook) {
	if s.createHook == nil {
		s.createHook = h
		return
	}
	s.createHook = task.CreateHooks{s.createHook, h}
}

// SetHostedGoal registers what gives a task's hosted session its new goal
// after the title, the description or the scenarios changed.
func (s *TaskService) SetHostedGoal(refresh func(context.Context, bson.ObjectID) error) {
	s.hostedGoal = refresh
}

// refreshHostedGoal never fails the edit: the run's durable check does the
// same again within a minute.
func (s *TaskService) refreshHostedGoal(ctx context.Context, t *model.Task) {
	if s.hostedGoal == nil {
		return
	}
	if err := s.hostedGoal(ctx, t.ID); err != nil {
		logctx.L(ctx, s.log).Warn("session goal deferred to the run workflow", zap.String("key", t.Key), zap.Error(err))
	}
}

// SetContentHook installs the hook called when the description or scenarios of a task change.
func (s *TaskService) SetContentHook(h task.ContentHook) { s.contentHook = h }

// SetLinkFilesHook installs the hook called when the linked repo files of a task change.
func (s *TaskService) SetLinkFilesHook(h task.LinkFilesHook) { s.linkFiles = h }

// notifyLinkFiles tells it what changed between two link lists, and nothing when
// the files are the same.
func (s *TaskService) notifyLinkFiles(ctx context.Context, id bson.ObjectID, old, now []model.Link) {
	was, is := model.FileKeys(old), model.FileKeys(now)
	added := slices.DeleteFunc(slices.Clone(is), func(k string) bool { return slices.Contains(was, k) })
	if len(added) > 0 || len(was) != len(is) {
		s.tellLinkFiles(ctx, id, added)
	}
}

// tellLinkFiles calls the hook. A failure never fails the edit.
func (s *TaskService) tellLinkFiles(ctx context.Context, id bson.ObjectID, added []string) {
	if s.linkFiles == nil {
		return
	}
	if err := s.linkFiles.OnLinkFiles(ctx, id, added); err != nil {
		logctx.L(ctx, s.log).Warn("link files hook failed", zap.String("task", id.Hex()), zap.Error(err))
	}
}

// notifyContentChanged tells the hook. A failure is logged and never fails the edit.
func (s *TaskService) notifyContentChanged(ctx context.Context, t *model.Task) {
	s.endSettling(ctx, t)
	if s.contentHook == nil {
		return
	}
	if err := s.contentHook.OnContentChanged(ctx, t); err != nil {
		logctx.L(ctx, s.log).Warn("content hook failed", zap.String("key", t.Key), zap.Error(err))
	}
}

// endSettling ends the step of the session that settles a text: t, just stored, has another
// one. When this fails the new reading ends it.
func (s *TaskService) endSettling(ctx context.Context, t *model.Task) {
	if t.Assignment == nil || t.Assignment.Settle == nil || t.SentBackText() != nil {
		return
	}
	store, ok := s.storage.(task.HandoffStorage)
	if !ok {
		return
	}
	if _, err := store.ClearAssignment(ctx, t.ID, t.Assignment, model.EndTextSettled, utc.Now()); err != nil {
		logctx.L(ctx, s.log).Warn("settled text: the assignment stays until the text is read again", zap.String("key", t.Key), zap.Error(err))
	}
}

// notifyCreated tells the hook about the new task. A failure is logged and
// never fails the creation that already happened.
func (s *TaskService) notifyCreated(ctx context.Context, t *model.Task) {
	if s.createHook == nil {
		return
	}
	if err := s.createHook.OnCreate(ctx, t); err != nil {
		logctx.L(ctx, s.log).Warn("create hook failed", zap.String("key", t.Key), zap.Error(err))
	}
}

// SetWake registers what plans the message for the moment a check task comes
// back. It reads the task itself and logs its own errors: the change is stored.
func (s *TaskService) SetWake(sync func(context.Context, bson.ObjectID)) { s.wake = sync }

// syncWake calls it when the task had such a moment before the change or has
// one now, so other tasks cost nothing.
func (s *TaskService) syncWake(ctx context.Context, id bson.ObjectID, before, now *time.Time) {
	if s.wake != nil && (before != nil || now != nil) {
		s.wake(ctx, id)
	}
}
