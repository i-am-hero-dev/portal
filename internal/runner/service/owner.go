package service

import (
	"context"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// caller is the person behind the request. One that names nobody in a shared
// tenant gets the tenant's id, which owns no machine there.
func caller(ctx context.Context) string { return actor.OwnerOr(ctx, tenant.MustGet(ctx)) }

// requireRunOwner refuses what only the owner of the run's machine may do:
// stop, continue or write to it, or read its session. Seeing the task is not
// enough.
func requireRunOwner(ctx context.Context, run *model.Run) error {
	if caller(ctx) != run.Owner() {
		return errx.Forbidden("this run is on another member's machine: only they can open or control it")
	}
	return nil
}
