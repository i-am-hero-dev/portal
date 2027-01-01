// Package service — merge_service.go merges duplicate tasks into one.
//
// Agents (and people) create duplicates. Merging keeps the target task and
// folds each source into it: the source description is appended, its tags
// are copied, its comments move to the target (marked "from <KEY>"), the
// tasks that check it check the target instead (merge_checks.go), a
// system comment on the target records what was merged, and the source gets
// a "merged-into:<KEY>" tag and is soft-deleted (its history stays in the
// database). Sources with subtasks are refused —
// moving subtasks is a decision the caller should make explicitly.
package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.uber.org/zap"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/logctx"
)

// maxMergeSources bounds one merge request.
const maxMergeSources = 20

// MergeService merges tasks using the task and comment services, so every
// step goes through their validation, events and history.
type MergeService struct {
	tasks    task.Service
	comments task.CommentService
	log      *zap.Logger
}

// checkMover is the task service's part that moves checks links; asserted
// when it is needed, so the test doubles of task.Service stay as they are.
type checkMover interface {
	MoveChecks(ctx context.Context, from, to *model.Task) (int, error)
}

var _ checkMover = (*TaskService)(nil)

// NewMergeService creates the service; all arguments are required.
func NewMergeService(tasks task.Service, comments task.CommentService, log *zap.Logger) (*MergeService, error) {
	if tasks == nil || comments == nil || log == nil {
		return nil, errors.New("merge service: tasks, comments and log are required")
	}
	return &MergeService{tasks: tasks, comments: comments, log: log}, nil
}

// Merge folds sourceIDs into targetID and returns the updated target.
// All sources are validated before anything is changed.
func (m *MergeService) Merge(ctx context.Context, targetID string, sourceIDs []string) (*model.Task, error) {
	if len(sourceIDs) == 0 || len(sourceIDs) > maxMergeSources {
		return nil, errx.Validation(fmt.Sprintf("merge needs 1 to %d source tasks", maxMergeSources))
	}
	target, err := m.tasks.GetByID(ctx, targetID)
	if err != nil {
		return nil, err
	}
	sources, err := m.validateSources(ctx, target, sourceIDs)
	if err != nil {
		return nil, err
	}

	desc := target.Description
	moved, checks := int64(0), 0
	keys := make([]string, 0, len(sources))
	for _, src := range sources {
		keys = append(keys, src.Key)
		if strings.TrimSpace(src.Description) != "" {
			desc += fmt.Sprintf("\n\n---\nMerged from %s (%s):\n\n%s", src.Key, src.Title, src.Description)
		}
	}
	if desc != target.Description {
		// desc holds the text as read above: refused when somebody wrote it since.
		if _, err := m.tasks.Update(ctx, target.ID.Hex(), &task.UpdateInput{From: target, Description: &desc}); err != nil {
			return nil, fmt.Errorf("append merged descriptions: %w", err)
		}
	}
	var refused []string // tags the target refuses, e.g. a repo: of another project
	for _, src := range sources {
		for _, tag := range src.Tags {
			if strings.HasPrefix(tag.Key, "merged-into") {
				continue
			}
			if _, err := m.tasks.SetTag(ctx, target.ID.Hex(), tag.Key, tag.Value); err != nil {
				logctx.L(ctx, m.log).Warn("copy tag during merge", zap.String("tag", tag.Key), zap.Error(err))
				refused = append(refused, tagText(tag)+" ("+err.Error()+")")
			}
		}
		n, err := m.comments.MoveToTask(ctx, src.ID.Hex(), target.ID.Hex(), src.Key)
		if err != nil {
			return nil, fmt.Errorf("move comments of %s: %w", src.Key, err)
		}
		moved += n
		if mover, ok := m.tasks.(checkMover); ok {
			c, err := mover.MoveChecks(ctx, src, target)
			if err != nil {
				return nil, fmt.Errorf("move checks of %s: %w", src.Key, err)
			}
			checks += c
		}
		if _, err := m.tasks.SetTag(ctx, src.ID.Hex(), "merged-into", target.Key); err != nil {
			return nil, fmt.Errorf("mark %s merged: %w", src.Key, err)
		}
		if err := m.tasks.Delete(ctx, src.ID.Hex()); err != nil {
			return nil, fmt.Errorf("remove merged task %s: %w", src.Key, err)
		}
	}
	note := fmt.Sprintf("Merged %s into this task.", strings.Join(keys, ", "))
	if moved > 0 {
		note += fmt.Sprintf(" Moved %d comment(s) here.", moved)
	}
	if checks > 0 {
		note += fmt.Sprintf(" %d check(s) now check this task.", checks)
	}
	if len(refused) > 0 {
		// Said on the task, not only in the log: the merge goes on without
		// them (HERO-179).
		note += " Tags not copied: " + strings.Join(refused, "; ") + "."
	}
	if _, err := m.comments.CreateTyped(ctx, target.ID.Hex(), note, model.CommentSystem); err != nil {
		logctx.L(ctx, m.log).Warn("merge comment failed", zap.Error(err))
	}
	logctx.L(ctx, m.log).Info("tasks merged", zap.String("target", target.Key), zap.Strings("sources", keys))
	return m.tasks.GetByID(ctx, target.ID.Hex())
}

// validateSources loads the sources and refuses the target itself,
// duplicates, and tasks that still have subtasks.
func (m *MergeService) validateSources(ctx context.Context, target *model.Task, ids []string) ([]*model.Task, error) {
	seen := map[string]bool{}
	out := make([]*model.Task, 0, len(ids))
	for _, id := range ids {
		src, err := m.tasks.GetByID(ctx, id)
		if err != nil {
			return nil, err
		}
		if src.ID == target.ID {
			return nil, errx.Validation("a task cannot be merged into itself")
		}
		if seen[src.ID.Hex()] {
			continue
		}
		seen[src.ID.Hex()] = true
		subs, err := m.tasks.ListSubtasks(ctx, src.ID.Hex())
		if err != nil {
			return nil, err
		}
		if len(subs) > 0 {
			return nil, errx.Validation(src.Key + " has subtasks; move or finish them before merging")
		}
		out = append(out, src)
	}
	return out, nil
}

// tagText is "key" or "key:value".
func tagText(t model.TagPair) string {
	if t.Value == "" {
		return t.Key
	}
	return t.Key + ":" + t.Value
}
