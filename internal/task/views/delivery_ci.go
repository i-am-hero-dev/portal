package views

import (
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// DeliveryCI is how the check of a pull request ended. What the run says of itself (Failed,
// Error) is untrusted text: templ escapes it, and URL becomes a link only through httpsURL.
type DeliveryCI struct {
	Label string // "ci passed" or "ci failed"
	Class string
	URL   string
	// Commits is the range that was tested, base..head, or the head alone.
	Commits string
	Took    string
	Tested  string
	Failed  string // the first test that failed; empty for a run that passed
	Error   string
}

const noTestNamed = "no failing test named"

func newDeliveryCI(p *deliverymodel.PR) *DeliveryCI {
	r := p.CI
	if r == nil {
		return nil
	}
	v := &DeliveryCI{Label: "ci passed", Class: "t-s-green", URL: r.URL, Commits: shortCommit(p.HeadSHA), Took: FormatDuration(r.EndedAt.Sub(r.StartedAt)), Tested: r.Tested}
	if r.Base != "" {
		v.Commits = shortCommit(r.Base) + ".." + v.Commits
	}
	if !r.Passed {
		v.Label, v.Class, v.Failed, v.Error = "ci failed", "t-s-red", r.Failed, r.Error
		if v.Failed == "" {
			v.Failed = noTestNamed
		}
	}
	if p.State == deliverymodel.PRClosed {
		v.Class = "t-s-out" // nobody has to act on it
	}
	return v
}

// Title says in words what the line says in short.
func (c *DeliveryCI) Title() string {
	var b strings.Builder
	b.WriteString(c.Label + " at " + c.Commits + " after " + c.Took)
	if c.Tested != "" {
		b.WriteString(", tested as the merge commit " + shortCommit(c.Tested))
	}
	return b.String()
}

func shortCommit(sha string) string { return sha[:min(8, len(sha))] }
