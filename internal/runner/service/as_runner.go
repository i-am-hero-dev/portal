package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
)

// AsRunner makes ctx act as rn: for the person who paired it, and under a name
// the other members of a shared tenant may read in history and comments.
func AsRunner(ctx context.Context, rn *model.Runner) context.Context {
	ctx = actor.WithOwner(ctx, rn.Owner())
	return actor.Set(ctx, actor.Actor{ID: rn.ID.Hex(), Type: actor.TypeAgent, Name: "runner " + rn.NameForTeam()})
}
