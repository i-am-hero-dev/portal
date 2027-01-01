// Package service — link_edit.go adds or removes one task link without
// resending the list (HERO-71); see task.LinkEditor.
package service

import (
	"context"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/answerby"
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
	if err = s.resolveChecks(ctx, oid, nil, clean); err != nil {
		return nil, err
	}
	before, err := s.storage.FindByID(ctx, oid)
	if err != nil {
		return nil, err
	}
	if err = model.SettleFileLinks(before.Links, clean); err != nil {
		return nil, err
	}
	link := clean[0]
	link.ByAgent, link.ByPerson = actedByAgent(ctx), person(ctx)
	entry := model.LinkChange{Label: model.LinkLabel(link), By: actorName(ctx), ByID: personID(ctx), At: utc.Now()}
	if err = s.storage.AddLink(ctx, oid, link, entry); err != nil {
		return nil, err
	}
	notify(ctx, s.watcher, task.Change{TaskID: oid, Kind: task.ChangeLink, Text: entry.Label})
	// A link that is added again is read again; one that was a file and got
	// another kind has its copy dropped.
	replaced := slices.DeleteFunc(slices.Clone(before.Links), func(l model.Link) bool { return l.URL != link.URL })
	if added := model.FileKeys(clean); len(added) > 0 || len(model.FileKeys(replaced)) > 0 {
		s.tellLinkFiles(answerby.PastRequest(ctx), oid, added)
	}
	return s.reloadAfterLinkChange(ctx, oid, nil)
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
	entry := model.LinkChange{Label: label, Removed: true, By: actorName(ctx), ByID: personID(ctx), At: utc.Now()}
	if err := s.storage.RemoveLink(ctx, oid, url, entry); err != nil {
		return nil, err
	}
	left := slices.DeleteFunc(slices.Clone(t.Links), func(l model.Link) bool { return l.URL == url })
	s.notifyLinkFiles(answerby.PastRequest(ctx), oid, t.Links, left)
	return s.reloadAfterLinkChange(ctx, oid, t.WakeAt())
}

// reloadAfterLinkChange re-reads the task and publishes the change; an open task
// page refreshes its Links panel, as after a full update of the list.
func (s *TaskService) reloadAfterLinkChange(ctx context.Context, oid bson.ObjectID, oldWake *time.Time) (*model.Task, error) {
	t, err := s.reloadAndPublish(ctx, oid, "links", "activity")
	if err != nil {
		return nil, err
	}
	s.syncWake(ctx, oid, oldWake, t.WakeAt())
	return t, nil
}
