package service

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

// GetByKey returns a task by the reference a person or agent has at hand.
// Besides the JIRA-like key ("HERO-1") it accepts the web links users paste
// into agent sessions — https://iamhero.dev/tasks/<id> and /t/<KEY> — and the
// bare 24-hex internal id (HERO-309). Every MCP tool that takes task_key goes
// through here, so they all understand the same forms.
//
// Both lookups are tenant-scoped in storage, so an id or link from another
// account answers "task not found" exactly like an unknown key.
func (s *TaskService) GetByKey(ctx context.Context, key string) (*model.Task, error) {
	ref := task.CleanRef(key)
	// A key always contains a dash, so a valid ObjectID hex can never be a key.
	var t *model.Task
	var err error
	if oid, perr := bson.ObjectIDFromHex(ref); perr == nil {
		t, err = s.storage.FindByID(ctx, oid)
	} else {
		t, err = s.storage.FindByKey(ctx, ref)
	}
	if err == nil {
		s.healMootQuestions(ctx, t)
	}
	return t, err
}
