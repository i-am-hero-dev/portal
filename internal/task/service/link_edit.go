// Package service — link_edit.go adds or removes one task link without
// resending the list (HERO-71); see task.LinkEditor.
package service

import (
	"context"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/utc"
)

var _ task.LinkEditor = (*TaskService)(nil)

// AddLink validates l like a link in a full list and writes it atomically.
func (s *TaskService) AddLink(ctx context.Context, taskID string, l model.Link) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	clean, err := model.NormalizeLinks([]model.Link{l})
	if err != nil {
		return nil, err
	}
	link := clean[0]
	link.ByAgent = actedByAgent(ctx)
	entry := model.LinkChange{Label: model.LinkLabel(link), By: actorName(ctx), At: utc.Now()}
	if err := s.storage.AddLink(ctx, oid, link, entry); err != nil {
		return nil, err
	}
	notify(ctx, s.watcher, task.Change{TaskID: oid, Kind: task.ChangeLink, Text: entry.Label})
	return s.reloadAfterTagChange(ctx, oid)
}

// RemoveLink removes the link with this URL. The log label is read first;
// the removal itself is one atomic $pull.
func (s *TaskService) RemoveLink(ctx context.Context, taskID, url string) (*model.Task, error) {
	oid, err := bson.ObjectIDFromHex(taskID)
	if err != nil {
		return nil, task.ErrTaskNotFound
	}
	url = strings.TrimSpace(url)
	t, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	label := model.LinkLabel(model.Link{URL: url})
	for _, l := range t.Links {
		if l.URL == url {
			label = model.LinkLabel(l)
		}
	}
	entry := model.LinkChange{Label: label, Removed: true, By: actorName(ctx), At: utc.Now()}
	if err := s.storage.RemoveLink(ctx, oid, url, entry); err != nil {
		return nil, err
	}
	return s.reloadAfterTagChange(ctx, oid)
}
