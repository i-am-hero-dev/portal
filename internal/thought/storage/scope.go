package storage

import (
	"context"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// errInboxScoped is returned to area-limited tokens: the inbox is not split
// by area (items get an area only when processed into a project), so
// reading it would show a work agent the owner's home notes. Such a token
// may still drop items in (Create is not guarded).
var errInboxScoped = errx.Forbidden("this token is limited to some areas: it can add to the inbox but not read or process it")

// denyScoped guards every inbox read and change.
func denyScoped(ctx context.Context) error {
	if areascope.From(ctx) != nil {
		return errInboxScoped
	}
	return nil
}
