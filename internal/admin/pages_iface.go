package admin

import (
	"context"

	"iamhero.dev/internal/admin/model"
)

// PageModerator is the owner's switch for published pages: turn a page, or
// every page of an account, off and on again. It is implemented by the page
// service through an adapter in the hub wiring, so this package does not
// import the pages one. Nothing is deleted: a switched-off page keeps its
// record and bytes.
type PageModerator interface {
	// DisablePage switches one page off by slug and returns its title.
	DisablePage(ctx context.Context, slug, reason string) (title string, err error)
	// EnablePage undoes DisablePage.
	EnablePage(ctx context.Context, slug string) error
	// DisableAccount switches off every page of a tenant and stops it from
	// publishing; it returns how many pages went dark.
	DisableAccount(ctx context.Context, tenantID, reason string) (int64, error)
	// EnableAccount undoes DisableAccount and returns how many pages came back.
	EnableAccount(ctx context.Context, tenantID string) (int64, error)
	// Takedowns lists what is switched off now (Label is left empty here).
	Takedowns(ctx context.Context) ([]model.Takedown, error)
}
