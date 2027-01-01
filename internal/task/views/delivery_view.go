package views

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

// DeliveryView is what the task page and list rows show about a task's
// delivery record (HERO-101): the furthest stage the work reached, and a
// warning when the owner closed the task before it was live. Every text
// field comes from GitHub events written by agents and is untrusted: templ
// escapes it, and a PR URL becomes a link only through httpsURL.
type DeliveryView struct {
	// Stage is the model stage: branch, pr, merged or deployed.
	Stage string
	// Label is the chip text: "branch", "PR #12", "merged" or "prod".
	Label string
	// Class is the chip colour, from the existing chip palette (light + dark).
	Class string
	// Warn is true for a done task whose work is not deployed: the chip
	// reads "done · not live" in the amber warning colour.
	Warn bool
	// When is the relative time of the latest deploy ("3 hours ago"); empty
	// for the other stages.
	When string
	// Branch is the first branch of the record (shortened); Commits counts
	// the commits that name the task.
	Branch  string
	Commits int
	// PRs are the pull requests to link, the open ones first.
	PRs []DeliveryPR
	// OpenPR is the number of a pull request that is open next to work that is
	// merged or deployed; 0 without one.
	OpenPR int
}

// DeliveryPR is one pull request of the record.
type DeliveryPR struct {
	Number int
	Title  string
	URL    string
	State  string
	CI     *DeliveryCI // how its check ended, nil when it did not yet
}

// maxDeliveryPRs bounds the PR links of the task page line.
const maxDeliveryPRs = 3

// NewDeliveryView converts a record for display. It returns nil when there
// is nothing to show (no record or no stage), so callers render nothing -
// the empty-state rule. status is the task status: done plus a stage short
// of "deployed" raises the warning.
func NewDeliveryView(d *deliverymodel.Delivery, status string) *DeliveryView {
	stage := d.Stage()
	if stage == deliverymodel.StageNone {
		return nil
	}
	v := &DeliveryView{Stage: stage, Commits: len(d.Commits)}
	switch stage {
	case deliverymodel.StageBranch:
		v.Label, v.Class = "branch", "t-s-out" // not t-c-gray: that is the type mark
	case deliverymodel.StagePR:
		v.Label, v.Class = "PR", "t-c-blue"
		for i := range d.PRs {
			if d.PRs[i].State == deliverymodel.PROpen {
				v.Label = fmt.Sprintf("PR #%d", d.PRs[i].Number)
				break
			}
		}
	case deliverymodel.StageMerged:
		v.Label, v.Class = "merged", "t-c-violet"
	case deliverymodel.StageDeployed:
		v.Class = "t-s-green"
		last := d.Deploys[0]
		for _, dp := range d.Deploys[1:] {
			if dp.At.After(last.At) {
				last = dp
			}
		}
		v.Label, v.When = envLabel(last.Env), FormatTimeAgo(last.At)
		if last.Env != deliverymodel.EnvProduction {
			v.Class = "t-c-blue" // green means live in prod only
		}
	}
	v.Warn = status == taskmodel.StatusDone && !d.Live()
	if len(d.Branches) > 0 {
		v.Branch = d.Branches[0].Name
	}
	if p := d.OpenPR(); p != nil && stage != deliverymodel.StagePR {
		v.OpenPR = p.Number
	}
	prs := slices.Clone(d.PRs)
	slices.SortStableFunc(prs, func(a, b deliverymodel.PR) int {
		return cmp.Compare(closedRank(&a), closedRank(&b))
	})
	for i := range prs {
		if len(v.PRs) == maxDeliveryPRs {
			break
		}
		p := &prs[i]
		v.PRs = append(v.PRs, DeliveryPR{Number: p.Number, Title: p.Title, URL: p.URL, State: p.State, CI: newDeliveryCI(p)})
	}
	return v
}

// closedRank puts an open pull request before the others.
func closedRank(p *deliverymodel.PR) int {
	if p.State == deliverymodel.PROpen {
		return 0
	}
	return 1
}

// envLabel shortens the production environment the way people say it.
func envLabel(env string) string {
	if env == deliverymodel.EnvProduction {
		return "prod"
	}
	return env
}

// ChipText is the text of the list-row badge: the warning replaces the stage
// because a row has room for one badge.
func (v *DeliveryView) ChipText() string {
	if v.Warn {
		return "done · not live"
	}
	if v.OpenPR > 0 {
		return fmt.Sprintf("%s · PR #%d open", v.Label, v.OpenPR)
	}
	return v.Label
}

// ChipClass is the colour of the list-row badge.
func (v *DeliveryView) ChipClass() string {
	if v.Warn {
		return "t-s-amber"
	}
	return v.Class
}

// Tooltip says the stage in words. It adds to the text of the badge, which is
// what a screen reader reads.
func (v *DeliveryView) Tooltip() string {
	var b strings.Builder
	b.WriteString("delivery: " + v.Label)
	if v.When != "" {
		b.WriteString(" " + v.When)
	}
	if v.OpenPR > 0 {
		fmt.Fprintf(&b, ", pull request #%d is open", v.OpenPR)
	}
	if v.Warn {
		b.WriteString(" - task is done but the work is not live")
	}
	return b.String()
}

// prLinkable reports whether a PR URL may be rendered as a link.
func prLinkable(u string) bool { return string(httpsURL(u)) != "#" }

// CommitsText is "1 commit" / "3 commits".
func (v *DeliveryView) CommitsText() string {
	if v.Commits == 1 {
		return "1 commit"
	}
	return fmt.Sprintf("%d commits", v.Commits)
}
