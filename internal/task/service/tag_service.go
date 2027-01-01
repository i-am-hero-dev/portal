// Package service — tag_service.go implements adding and removing task tags.
package service

import (
	"context"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// SetTag validates the tag, stores it and returns the updated task.
// Setting an existing key replaces its value.
func (s *TaskService) SetTag(ctx context.Context, taskID, key, value string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	tag, err := model.NewTagPair(key, value)
	if err != nil {
		return nil, err
	}
	if s.tagChecker != nil {
		t, ferr := s.storage.FindByID(ctx, oid)
		if ferr != nil {
			return nil, ferr
		}
		if cerr := s.tagChecker.CheckTag(ctx, t, tag); cerr != nil {
			return nil, cerr
		}
	}
	if err := s.storage.SetTag(ctx, oid, tag, actorName(ctx), personID(ctx)); err != nil {
		return nil, err
	}
	return s.reloadAfterTagChange(ctx, oid)
}

// SetTagChecker installs the hub's tag checker (repo: values, HERO-164).
// A setter, not a Config field: the checker needs the project routes, which
// are wired after the task service.
func (s *TaskService) SetTagChecker(c task.TagChecker) { s.tagChecker = c }

// TagChecker returns the installed checker (nil if none), so the hub can
// put another check in front of it (contexts, HERO-319).
func (s *TaskService) TagChecker() task.TagChecker { return s.tagChecker }

// RemoveTag removes "key:value" (that value only) or "key" (every value of
// the key) and returns the updated task. The key is normalised the same way
// as in SetTag, so "@Home" removes "home".
func (s *TaskService) RemoveTag(ctx context.Context, taskID, key string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	k, v, _ := strings.Cut(key, ":")
	tag, err := model.NewTagPair(k, v)
	if err != nil {
		return nil, err
	}
	if err := s.storage.RemoveTag(ctx, oid, tag, actorName(ctx), personID(ctx)); err != nil {
		return nil, err
	}
	return s.reloadAfterTagChange(ctx, oid)
}

// reloadAfterTagChange re-reads the task and publishes task.updated so
// webhook and agent subscribers see tag changes like any other edit.
func (s *TaskService) reloadAfterTagChange(ctx context.Context, oid bson.ObjectID) (*model.Task, error) {
	t, err := s.reloadAndPublish(ctx, oid, "tags", "tier", "runs", "activity")
	if err != nil {
		return nil, err
	}
	logctx.L(ctx, s.log).Info("task tags changed", zap.String("key", t.Key), zap.Int("tags", len(t.Tags)))
	return t, nil
}

// reloadAndPublish re-reads the task and publishes task.updated; panels are the
// parts of an open task page that must refresh.
func (s *TaskService) reloadAndPublish(ctx context.Context, oid bson.ObjectID, panels ...string) (*model.Task, error) {
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, fmt.Errorf("reload changed task: %w", err)
	}
	s.publishEvent(ctx, "task.updated", tenant.MustGet(ctx), t, panels...)
	return t, nil
}

// personID is the person whom a "you" of the tag log means, "" for every other actor. A key
// of the type user has its own actor id, so the person is the key's owner.
func personID(ctx context.Context) string {
	if actedByAgent(ctx) {
		return ""
	}
	return person(ctx)
}

// actorName is who the tag log credits: "you" only for a user actor (a session or a key of
// the type user), since the template: tag trusts "you"; an agent by its token name; anything
// else (webhooks, the system) by its name or "system".
func actorName(ctx context.Context) string {
	who := actor.FromContext(ctx, tenant.MustGet(ctx))
	switch {
	case who.Type == actor.TypeUser || who.Type == "":
		return "you"
	case who.Name != "":
		return who.Name
	case who.Type == actor.TypeAgent:
		return "agent"
	}
	return string(actor.TypeSystem)
}
