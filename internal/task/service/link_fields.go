// Package service — link_fields.go applies the structured links of a task on
// create and update. Validation lives in model.NormalizeLinks; this file only
// maps "nil = unchanged, empty = clear" onto the task.
package service

import (
	"context"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// applyLinks replaces t.Links when the update carries a list. A nil pointer
// leaves links alone; a pointer to an empty list clears them (same
// semantics as depends_on).
func (s *TaskService) applyLinks(ctx context.Context, t *model.Task, in *task.UpdateInput) error {
	// Reset first: the task may be a reused in-memory copy carrying the log
	// of an earlier edit, which must not be pushed twice.
	t.PendingLinkLog = nil
	if err := applySource(ctx, t, in); err != nil {
		return err
	}
	if in.Links == nil {
		return nil
	}
	links, err := model.NormalizeLinks(*in.Links)
	if err != nil {
		return err
	}
	if err := s.resolveChecks(ctx, t.ID, t.Links, links); err != nil {
		return err
	}
	if err := model.SettleFileLinks(t.Links, links); err != nil {
		return err
	}
	stampLinkAuthors(ctx, t.Links, links)
	// The log is computed here, where both lists are known; storage.Update
	// pushes it in the same write as the new list.
	t.PendingLinkLog = append(t.PendingLinkLog, signLinks(ctx, model.DiffLinks(t.Links, links, actorName(ctx), utc.Now()))...)
	t.Links = links
	return nil
}

// applyCreateLinks sets the links of a new task and logs each as added.
func (s *TaskService) applyCreateLinks(ctx context.Context, t *model.Task, in *task.CreateInput) error {
	links, err := model.NormalizeLinks(in.Links)
	if err != nil {
		return err
	}
	if err := s.resolveChecks(ctx, t.ID, nil, links); err != nil {
		return err
	}
	if err := model.SettleFileLinks(nil, links); err != nil {
		return err
	}
	stampLinkAuthors(ctx, nil, links)
	t.Links = links
	t.LinkHistory = signLinks(ctx, model.DiffLinks(nil, links, actorName(ctx), utc.Now()))
	return applyCreateSource(ctx, t, in)
}

// stampLinkAuthors sets Link.ByAgent and Link.ByPerson on a freshly
// normalized list. A link whose URL is already in old keeps the old values, so
// an agent (or another member) that resends the whole list does not take over
// somebody's link; a new URL is marked by who is acting now. So is a link that
// becomes a file: the file is read with that person's access to GitHub, and an
// edit by one member must not use another's.
func stampLinkAuthors(ctx context.Context, old, links []model.Link) {
	was := make(map[string]model.Link, len(old))
	for _, l := range old {
		was[l.URL] = l
	}
	for i := range links {
		l, known := was[links[i].URL]
		if known && (links[i].Kind != model.LinkFile || l.Kind == model.LinkFile) {
			links[i].ByAgent, links[i].ByPerson = l.ByAgent, l.ByPerson
		} else {
			links[i].ByAgent, links[i].ByPerson = actedByAgent(ctx), person(ctx)
		}
	}
}

// person is who a link or source added now belongs to: the person behind the
// request, else (a worker) the tenant.
func person(ctx context.Context) string { return actor.OwnerOr(ctx, tenant.MustGet(ctx)) }

// actedByAgent reports whether the request is an agent's or the system's
// rather than a person's (browser session or a user-type token).
func actedByAgent(ctx context.Context) bool {
	return actor.FromContext(ctx, tenant.MustGet(ctx)).Type != actor.TypeUser
}
