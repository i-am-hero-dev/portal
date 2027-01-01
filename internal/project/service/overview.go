package service

import (
	"strings"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/utc"
)

// applyOverview sets the project overview from an update (nil = unchanged).
// The time is stamped only on a real change, so a form that re-sends the same
// text does not make the overview look freshly updated; clearing it also
// clears the time, so an empty overview never shows "updated".
func applyOverview(p *model.Project, in *string) {
	if in == nil {
		return
	}
	ov := strings.TrimSpace(*in)
	if ov == p.Overview {
		return
	}
	p.Overview = ov
	p.OverviewUpdatedAt = nil
	if ov != "" {
		now := utc.Now()
		p.OverviewUpdatedAt = &now
	}
}
