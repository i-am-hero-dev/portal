package model

import (
	"slices"
	"time"
)

// MergeGate is what the last look of the auto-merge found for one head, check by check. It
// is shown; BuildOpen reads it for the build, and the orchestrator for a merge that waits for checks.
type MergeGate struct {
	SHA string `bson:"sha"`
	// Build is the name of the check that the label starts, "" when no label starts one.
	Build string `bson:"build,omitempty"`
	// BuildKnown: the look read the rules, so an empty Build says that there is none.
	BuildKnown bool `bson:"buildKnown,omitempty"`
	// Built: the look found every check of the head green, that one included.
	Built bool `bson:"built,omitempty"`
	// At is when the look began.
	At     time.Time   `bson:"at"`
	Checks []GateCheck `bson:"checks"`
}

// GateCheck is one condition of a merge.
type GateCheck struct {
	Name   string `bson:"name"`
	State  string `bson:"state"`
	Reason string `bson:"reason,omitempty"`
	URL    string `bson:"url,omitempty"`
	// Later are the scenarios that can only be answered after the merge.
	Later []string `bson:"later,omitempty"`
}

func (c GateCheck) equal(o GateCheck) bool { //nolint:gocritic // a small row, as slices.EqualFunc wants it
	return c.Name == o.Name && c.State == o.State && c.Reason == o.Reason && c.URL == o.URL && slices.Equal(c.Later, o.Later)
}

// The conditions of a merge, in the order in which they are looked at.
const (
	GatePull    = "pull_request"
	GateCI      = "checks"
	GateTier    = "tier"
	GateReviews = "reviews"
	// GateTierReviews are the reviews that the tier asks for besides the one of the head.
	GateTierReviews = "tier_reviews"
	GateScenarios   = "scenarios"
)

// What a condition can be.
const (
	GatePassed = "passed"
	GateWaits  = "waits"
	GateHolds  = "holds"
	// GateSession: nothing is wrong, but a session merges it and not iamhero.
	GateSession = "session"
	// GateOff: it does not apply to this pull request.
	GateOff = "off"
	// GateUnseen: one before it was not passed, so it was not looked at.
	GateUnseen = "unseen"
)

// SetGate keeps what a look found. It is refused for a pull request that is not open, for a
// head that is not the last one, and for a look that began before the one that is there.
// news: an open page would show something else now.
func (d *Delivery) SetGate(repo string, number int, g *MergeGate) (kept, news bool) {
	p := d.FindPR(repo, number)
	if p == nil || p.State != PROpen || p.HeadSHA != g.SHA {
		return false, false
	}
	have := p.GateNow()
	if have != nil && have.At.After(g.At) {
		return false, false
	}
	p.Gate = g
	if g.BuildKnown || g.Build != "" { // a look that could not read the rules forgets no name
		p.Build = g.Build
	}
	return true, have == nil || !slices.EqualFunc(have.Checks, g.Checks, GateCheck.equal)
}

// GateNow is what the last look found for the head that the pull request has now, nil when
// there was none.
func (p *PR) GateNow() *MergeGate {
	if p.Gate == nil || p.Gate.SHA != p.HeadSHA {
		return nil
	}
	return p.Gate
}
