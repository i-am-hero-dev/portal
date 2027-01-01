package devicelogin

import (
	"slices"
	"strings"
	"time"

	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// SessionDays are the session lengths the approving person can grant.
var SessionDays = []int{1, 7, 30}

// Grant is what the approving person chose.
type Grant struct {
	// ApproverID is the signed-in user.
	ApproverID string
	// ApproverAreas is the approving session's own area limit (nil = none)
	// and ApproverExpires its hard expiry (zero = none). A limited session
	// can only hand out part of what it has.
	ApproverAreas   []string
	ApproverExpires time.Time
	// AllAreas grants every area; otherwise Areas lists them.
	AllAreas bool
	Areas    []string
	// KnownAreas are the area names that exist, to spell the choice.
	KnownAreas []string
	Days       int
}

// resolve validates the grant and returns the areas (nil = all) and the lifetime.
func (g *Grant) resolve(now time.Time) (areas []string, life time.Duration, err error) {
	if !slices.Contains(SessionDays, g.Days) {
		return nil, 0, errx.Validation("session length must be 1, 7 or 30 days")
	}
	life = time.Duration(g.Days) * 24 * time.Hour
	if !g.ApproverExpires.IsZero() {
		// A limited sign-in cannot outlive the one that approved it.
		life = min(life, g.ApproverExpires.Sub(now))
	}
	if life <= 0 {
		return nil, 0, errx.Forbidden("this sign-in has expired")
	}
	limited := len(g.ApproverAreas) > 0
	if g.AllAreas {
		if limited {
			return nil, 0, errx.Forbidden("this sign-in is limited to " + strings.Join(g.ApproverAreas, ", ") + " and cannot grant access to all areas")
		}
		return nil, life, nil
	}
	if len(g.Areas) == 0 {
		return nil, 0, errx.Validation("pick at least one area, or choose all areas")
	}
	for _, a := range g.Areas {
		if !areascope.Contains(g.KnownAreas, a) {
			return nil, 0, errx.Validation("unknown area: " + a)
		}
		if limited && !areascope.Contains(g.ApproverAreas, a) {
			return nil, 0, errx.Forbidden("this sign-in cannot grant the area " + a)
		}
		areas = append(areas, areascope.Canonical(a, g.KnownAreas))
	}
	return areas, life, nil
}
