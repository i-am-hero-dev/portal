package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// LinkEditor adds or removes one link of a task without resending the list
// (HERO-71). Each call is one atomic update of the links array, so two
// agents adding links at the same time both keep theirs. Implemented by the
// task service; kept out of Service so its many test doubles stay as they are.
type LinkEditor interface {
	// AddLink appends l, or replaces the kind/title/note of the link with
	// the same URL. Fails when the task already has MaxLinksPerTask links.
	AddLink(ctx context.Context, taskID string, l model.Link) (*model.Task, error)
	// RemoveLink removes the link with this URL; NotFound when there is none.
	RemoveLink(ctx context.Context, taskID, url string) (*model.Task, error)
}

// LinkConfirmer lets the owner confirm a link an agent added (HERO-274), so
// agents may open it with vault_link. Only a person may confirm: an agent's
// or the system's request is refused, otherwise an agent could add a link to
// any vault file and confirm it itself.
type LinkConfirmer interface {
	ConfirmLink(ctx context.Context, taskID, url string) (*model.Task, error)
}
