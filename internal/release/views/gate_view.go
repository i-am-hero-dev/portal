package views

import (
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
)

// gateChip is the state of one condition of the merge and the class of its chip.
func gateChip(state string) (text, class string) {
	switch state {
	case deliverymodel.GatePassed:
		return "PASSED", "t-s-green"
	case deliverymodel.GateWaits:
		return "WAITS", chipPlain
	case deliverymodel.GateHolds:
		return "BLOCKS", chipAmber
	case deliverymodel.GateSession:
		return "BY SESSION", chipPlain
	case deliverymodel.GateOff:
		return "NOT ASKED", chipPlain
	}
	return "NOT YET", chipPlain
}

// gateLabel says where the link of a condition goes. It starts with the visible name.
func gateLabel(c *deliverymodel.GateCheck, p *release.Pull, outside bool) string {
	to := ", on this page"
	if outside {
		to = ", on GitHub, new tab"
	}
	return gateName(c.Name) + " of " + pullRef(p) + to
}

// gateReason says why, and which scenarios come after the merge.
func gateReason(c *deliverymodel.GateCheck) string {
	if len(c.Later) == 0 {
		return c.Reason
	}
	later := "to check after the merge: " + strings.Join(c.Later, ", ")
	if c.Reason == "" {
		return later
	}
	return c.Reason + "; " + later
}

func gateName(name string) string {
	switch name {
	case deliverymodel.GatePull:
		return "pull request"
	case deliverymodel.GateCI:
		return "GitHub checks"
	case deliverymodel.GateTier:
		return "tier rules"
	case deliverymodel.GateReviews:
		return "code review"
	case deliverymodel.GateTierReviews:
		return "reviews of the tier"
	}
	return name
}

// gateLink is where a condition is explained: the log of a failed check, the checks of the pull request, else its block
// on the task page. "" when there is none; outside: it leaves iamhero.
func gateLink(c *deliverymodel.GateCheck) (href string, outside bool) {
	if c.URL != "" {
		return c.URL, true
	}
	if c.State == deliverymodel.GateUnseen || c.State == deliverymodel.GateOff {
		return "", false
	}
	switch c.Name {
	case deliverymodel.GateTier:
		return "#task-tier-link", false
	case deliverymodel.GateReviews, deliverymodel.GateTierReviews:
		return "#task-tabs", false // the verdicts are comments
	case deliverymodel.GateScenarios:
		return "#task-scenarios", false
	}
	return "", false
}
