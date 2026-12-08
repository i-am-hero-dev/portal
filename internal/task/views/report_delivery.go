package views

import (
	"fmt"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// WithDelivery attaches the task's delivery record to the report card
// (HERO-254). Delivery is never required: a nil view (no record) adds
// nothing, and the report renders exactly as before.
func (d ReportsData) WithDelivery(v *DeliveryView) ReportsData {
	d.Delivery = v
	return d
}

// deliveryLines are the machine-evidence lines of a delivery: "deployed to
// prod 3 hours ago" and one line per merged PR (or just "merged" when the
// record has no PR, e.g. a push straight to the default branch). A task
// whose work only reached a branch or an open PR has shown nothing yet, so
// it gets no lines.
func deliveryLines(v *DeliveryView) []string {
	if v == nil || (v.Stage != deliverymodel.StageMerged && v.Stage != deliverymodel.StageDeployed) {
		return nil
	}
	var out []string
	if v.Stage == deliverymodel.StageDeployed {
		line := "deployed to " + v.Label
		if v.When != "" {
			line += " " + v.When
		}
		out = append(out, line)
	}
	for _, p := range v.PRs {
		if p.State == deliverymodel.PRMerged {
			out = append(out, fmt.Sprintf("merged PR #%d", p.Number))
		}
	}
	if len(out) == 0 {
		out = append(out, "merged to the default branch")
	}
	return out
}
