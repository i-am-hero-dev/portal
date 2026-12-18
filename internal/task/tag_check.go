package task

import (
	"context"

	"iamhero.dev/internal/task/model"
)

// TagChecker validates a tag against things outside the task domain before
// it is stored. The first user is `repo:` (HERO-164): its value must name
// one of the task's project's repos, so an agent run never prepares a repo
// the project does not own. The hub implements it; the task service only
// calls it.
type TagChecker interface {
	// CheckTag returns a validation error (errx.Validation) with the reason,
	// or nil when the tag may be set on t.
	CheckTag(ctx context.Context, t *model.Task, tag model.TagPair) error
}
