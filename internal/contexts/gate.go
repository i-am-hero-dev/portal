package contexts

import (
	"context"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// Gate is the task.TagChecker that keeps plain tags inside the registry
// (HERO-319): an agent may only set a context that exists; the refusal
// lists the closest ones so it can pick, or create_context when none fits.
// A person (web UI) and the system are not refused: their new context is
// registered without a description, flagged for one. key:value tags go to
// Next (repo:, template:).
type Gate struct {
	Contexts *Service
	Next     task.TagChecker // optional
}

var _ task.TagChecker = Gate{}

// CheckTag implements task.TagChecker.
func (g Gate) CheckTag(ctx context.Context, t *taskmodel.Task, tag taskmodel.TagPair) error {
	if g.Next != nil {
		if err := g.Next.CheckTag(ctx, t, tag); err != nil {
			return err
		}
	}
	if tag.Value != "" || isKeyed(tag.Key) {
		return nil
	}
	if actor.FromContext(ctx, "").Type != actor.TypeAgent {
		return g.Contexts.Ensure(ctx, tag.Key)
	}
	ok, err := g.Contexts.Exists(ctx, tag.Key)
	if err != nil || ok {
		return err
	}
	ranked, err := g.Contexts.Rank(ctx, tag.Key+" "+t.Title)
	if err != nil {
		return err
	}
	msg := "context " + tag.Key + " does not exist; agents use existing contexts. "
	if len(ranked) > 0 {
		msg += "Closest for this task: " + Format(ranked, 5) + ". "
	}
	return errx.Validation(msg + "If none fits, call create_context with a name and a description of where or with what such tasks are done.")
}

// keyed are keys that always need a value; a bare one is not a context and
// Next has already refused it.
func isKeyed(key string) bool { return key == "repo" || key == "template" }
