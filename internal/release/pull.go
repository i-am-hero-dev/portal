package release

import (
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/taskkey"
	"iamhero.dev/pkg/utc"
)

// Pull is an open pull request of a task with what keeps it from being merged.
type Pull struct {
	TaskID  bson.ObjectID
	TaskKey string
	*deliverymodel.PR
	// Reviewed is what the reviews of the task say of the head: ReviewOK,
	// ReviewBack or "" for no review that counts.
	Reviewed string
	// Waits says why it is not merged, in the words of the first rule that holds it.
	Waits string
	// Merge is how iamhero last judged this head, nil when it did not.
	Merge *deliverymodel.AutoMerge
	// Builds are those of the head that the owner asked for.
	Builds []deliverymodel.HandBuild
}

// What the reviews say of a head.
const (
	ReviewOK   = "ok"
	ReviewBack = "back"
)

const (
	nothingHolds = "nothing recorded holds it"
	ifByItself   = ". If the project merges by itself, it waits for running checks or for an ok of another model than the author's; if not, a person merges it"
)

// Pulls are the open pull requests of the record. verdicts are those of its task.
func Pulls(d *deliverymodel.Delivery, verdicts []Verdict) []Pull {
	var out []Pull
	for i := range d.PRs {
		if d.PRs[i].State == deliverymodel.PROpen {
			out = append(out, pullOf(d, &d.PRs[i], verdicts))
		}
	}
	return out
}

func pullOf(d *deliverymodel.Delivery, pr *deliverymodel.PR, verdicts []Verdict) Pull {
	p := Pull{TaskID: d.TaskID, TaskKey: d.TaskKey, PR: pr, Merge: d.FindAutoMerge(strings.ToLower(pr.Repo), pr.Number, pr.HeadSHA)}
	var block *Block
	if pr.HeadSHA != "" {
		block = JudgeHead(d.TaskKey, pr.HeadSHA, verdicts)
		switch {
		case block == nil:
			p.Reviewed = ReviewOK
		case block.Reason == ReasonBack:
			p.Reviewed = ReviewBack
		}
	}
	p.Waits = p.waits(block)
	p.Builds = deliverymodel.Builds([]deliverymodel.Delivery{*d}, pr.Repo, pr.Number, pr.HeadSHA)
	return p
}

// waits goes through the rules in the order in which somebody has to act.
func (p *Pull) waits(block *Block) string {
	if h := p.Hold(); h != nil {
		return deliverymodel.HoldPrefix + h.Reason
	}
	other, ofAgents := p.AgentTask()
	byPerson := "its branch is not " + taskkey.Branch(p.TaskKey) + ", so a person merges it on GitHub"
	also := "" // it cannot be put on hold either, so this is said in every state
	if !ofAgents {
		also = "; " + byPerson
	}
	if p.HeadSHA == "" {
		return "its last commit is not known yet: the next event of GitHub tells it" + also
	}
	if failed := p.FailedChecks(); len(failed) > 0 {
		return "checks that did not pass: " + strings.Join(failed, ", ") + also
	}
	own := p.Branch == taskkey.Branch(p.TaskKey)
	switch {
	case !own && ofAgents:
		return "iamhero merges it as the work of " + other + ": that task says what it waits for"
	case !own:
		return byPerson
	case block != nil:
		return block.Detail
	case p.Merge != nil && p.Merge.MergeGoingOn(utc.Now()):
		return "iamhero is merging it"
	case p.Merge != nil && p.Merge.Outcome == deliverymodel.AutoMergeMerging:
		return "GitHub did not answer when iamhero merged it: the next finished check or verdict tries again"
	}
	why, at := p.lastLook()
	newer := p.Merge == nil || at.After(p.Merge.At) // else it is what outdated may have ruled out
	switch {
	case why != "" && newer:
		return "at the last look of iamhero (" + utcMinute(at) + "): " + why
	case p.Merge != nil && p.Merge.Reason != "" && !p.outdated():
		return "at the last look of iamhero: " + p.Merge.Reason
	case p.GateNow() == nil && p.Merge == nil:
		return nothingHolds + ", and no look of iamhero at this commit is recorded" + ifByItself
	}
	return nothingHolds + ifByItself
}

// lastLook is what kept the head back when auto-merge last looked at it, and when that look
// began. Most looks end in a wait, which leaves no AutoMerge. "" when nothing did.
func (p *Pull) lastLook() (why string, at time.Time) {
	g := p.GateNow()
	if g == nil {
		return "", time.Time{}
	}
	var open []string
	for i := range g.Checks {
		c := &g.Checks[i]
		if c.Reason != "" && slices.Contains([]string{deliverymodel.GateWaits, deliverymodel.GateHolds, deliverymodel.GateSession}, c.State) {
			open = append(open, c.Reason)
		}
	}
	return strings.Join(open, "; "), g.At
}

// outdated: the hold that stopped the merge was cleared, or a check ended after
// iamhero saw one fail.
func (p *Pull) outdated() bool {
	return strings.HasPrefix(p.Merge.Reason, deliverymodel.HoldPrefix) ||
		p.Merge.Outcome == deliverymodel.AutoMergeCheckFailed && slices.ContainsFunc(p.Checks, func(c deliverymodel.PRCheck) bool { return c.At.After(p.Merge.At) })
}

// FailedChecks are the names of the finished checks of the head that did not pass.
func (p *Pull) FailedChecks() []string {
	var out []string
	for _, c := range p.Checks {
		if !slices.Contains([]string{"success", "neutral", "skipped"}, c.Conclusion) {
			out = append(out, c.Name)
		}
	}
	slices.Sort(out)
	return out
}
