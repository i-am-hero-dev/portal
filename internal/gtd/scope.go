package gtd

import (
	"context"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// denyScoped refuses owner-wide settings (tag holds, perspectives) to an
// area-limited token: they change what the owner sees in every area, not
// only in the token's own.
func denyScoped(ctx context.Context) error {
	if areascope.From(ctx) != nil {
		return errx.Forbidden("this token is limited to some areas: it cannot change tag holds or perspectives")
	}
	return nil
}
