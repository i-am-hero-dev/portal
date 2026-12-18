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
func applyLinks(ctx context.Context, t *model.Task, in *task.UpdateInput) error {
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
	stampLinkAuthors(ctx, t.Links, links)
	// The log is computed here, where both lists are known; storage.Update
	// pushes it in the same write as the new list.
	t.PendingLinkLog = append(t.PendingLinkLog, model.DiffLinks(t.Links, links, actorName(ctx), utc.Now())...)
	t.Links = links
	return nil
}

// applyCreateLinks sets the links of a new task and logs each as added.
func applyCreateLinks(ctx context.Context, t *model.Task, in *task.CreateInput) error {
	links, err := model.NormalizeLinks(in.Links)
	if err != nil {
		return err
	}
	stampLinkAuthors(ctx, nil, links)
	t.Links = links
	t.LinkHistory = model.DiffLinks(nil, links, actorName(ctx), utc.Now())
	return applyCreateSource(ctx, t, in)
}

// stampLinkAuthors sets Link.ByAgent on a freshly normalized list. A link
// whose URL is already in old keeps the old value, so an agent that resends
// the whole list does not take over a person's link; a new URL is marked by
// who is acting now (HERO-264).
func stampLinkAuthors(ctx context.Context, old, links []model.Link) {
	was := make(map[string]bool, len(old))
	for _, l := range old {
		was[l.URL] = l.ByAgent
	}
	for i := range links {
		if byAgent, known := was[links[i].URL]; known {
			links[i].ByAgent = byAgent
		} else {
			links[i].ByAgent = actedByAgent(ctx)
		}
	}
}

// actedByAgent reports whether the request is an agent's or the system's
// rather than a person's (browser session or a user-type token).
func actedByAgent(ctx context.Context) bool {
	return actor.FromContext(ctx, tenant.MustGet(ctx)).Type != actor.TypeUser
}
