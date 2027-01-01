package web

import (
	"github.com/gofiber/fiber/v3"

	"iamhero.dev/internal/gtd"
)

// perspectiveFilter is the filter a perspective page shows: the saved one,
// narrowed further by the filter bar for this visit.
//
// The narrowing fields (context, project, search, unclaimed) are replaced
// as a group when the URL names any of them. The tier and the status are told by
// presence, not by value: "tier=" (what the "any" chip links to) clears the
// saved tier, no tier param at all opens the saved one. A saved one also makes
// every link of the page carry the param (TierExplicit, StatusExplicit), so it
// is never brought back by a link that merely lost it.
func perspectiveFilter(c fiber.Ctx, saved gtd.Filter) gtd.Filter {
	f := saved
	q := gtd.FilterFromQuery(c, f.View)
	if q.Tag != "" || q.ProjectID != "" || q.Search != "" || q.Unclaimed || q.Mine {
		f.Tag, f.ProjectID, f.Search, f.Unclaimed, f.Mine = q.Tag, q.ProjectID, q.Search, q.Unclaimed, q.Mine
	}
	if c.RequestCtx().QueryArgs().Has("status") {
		f.Status = q.Status
	}
	f.StatusExplicit = saved.Status != ""
	if c.RequestCtx().QueryArgs().Has("tier") {
		f.Tier = c.Query("tier")
	}
	f.TierExplicit = saved.Tier != ""
	f.TierSaved = f.TierExplicit && f.Tier == saved.Tier
	return f
}
