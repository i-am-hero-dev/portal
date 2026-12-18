package web

import (
	"context"

	"iamhero.dev/pkg/areascope"
)

// inboxCount is the number of inbox items to show in counts. An
// area-limited sign-in (token or session) may add to the inbox but never read
// it, so it sees 0 instead of the page failing on the refused list.
func (h *Handler) inboxCount(ctx context.Context) (int, error) {
	if areascope.From(ctx) != nil {
		return 0, nil
	}
	items, err := h.inbox.List(ctx)
	return len(items), err
}
