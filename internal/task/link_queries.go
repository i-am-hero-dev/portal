package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// MaxTasksByLink caps ListByLink: a link shared by more tasks than this is
// a hub (a team wiki root), and the newest tasks are what anyone looks for.
const MaxTasksByLink = 200

// LinkQueries answers "which tasks share this link". It is a separate
// interface from Service so the many Service stubs need no new methods, and
// consumers (list page, link panel, MCP) depend on exactly this much.
type LinkQueries interface {
	// ListByLink returns the open and done tasks of the caller's tenant and
	// area scope whose links include key (a model.LinkKey), newest first,
	// at most MaxTasksByLink. Cancelled and deleted tasks are left out.
	ListByLink(ctx context.Context, key string) ([]*model.Task, error)
	// CountByLinks returns, per key, how many tasks have a link with that
	// key (same scope and exclusions as ListByLink). Keys nobody uses are
	// absent. One query for any number of keys.
	CountByLinks(ctx context.Context, keys []string) (map[string]int, error)
}

// LinkStorage is the storage side of LinkQueries.
type LinkStorage interface {
	FindByLinkKey(ctx context.Context, key string, limit int) ([]*model.Task, error)
	CountByLinkKeys(ctx context.Context, keys []string) (map[string]int, error)
}
