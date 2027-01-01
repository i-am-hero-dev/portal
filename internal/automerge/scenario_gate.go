package automerge

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// scenariosWait: the head is judged again with what the scenarios say now.
const scenariosWait = "a scenario lost its pass just before the merge"

// scenarioGate holds a merge that every other rule allows while a scenario that can be proven
// before the merge has no pass, when the tier asks for that. It comes after the reviews: an
// ok may bring the answers. The start of the checks is never held, a scenario may be about them.
func (a *Activity) scenarioGate(ctx context.Context, t *taskmodel.Task, f *Facts, pr *PRState, checks []Check, d Decision) (Decision, model.GateCheck, error) {
	// What comes after the merge is shown whatever holds the merge now.
	c := model.GateCheck{Name: model.GateScenarios, State: model.GateUnseen, Later: t.ProofBeforeMerge(&taskmodel.HeadChecks{}).Later}
	if d.Action != ActionMerge {
		return d, c, nil
	}
	if !slices.Contains(d.tierChecks, tasktier.CheckScenarios) {
		c.State, c.Reason = model.GateOff, "the tier does not ask for them"
		return d, c, nil
	}
	now, err := a.Tasks.Get(ctx, t.ID) // t is from before the reviews were read
	if err != nil {
		return d, c, fmt.Errorf("load the scenarios: %w", err)
	}
	d.proof = f.headChecks(pr, checks)
	p := now.ProofBeforeMerge(d.proof)
	c.Later = p.Later
	if len(p.Open) == 0 {
		c.State, c.Reason = model.GatePassed, fmt.Sprintf("%d proven", p.Proven)
		if p.Proven == 0 {
			c.Reason = "the task has none to prove"
		}
		return d, c, nil
	}
	// The hold is told by the full reasons: two that differ only at the end are two.
	open := grouped(p.Open)
	c.State, c.Reason = model.GateHolds, open.text(shortWhy)
	return Decision{Action: ActionBlock, Reason: "scenarios without a pass: " + open.text(nil) + ". Answer them in a report, or the owner accepts them on the task"}, c, nil
}

// headChecks are the checks of the head that count, by the allowed apps.
func (f *Facts) headChecks(pr *PRState, checks []Check) *taskmodel.HeadChecks {
	out := &taskmodel.HeadChecks{Repo: f.Repo, SHA: pr.HeadSHA}
	counted := f.counted(pr, checks)
	for i := range counted {
		c := &counted[i]
		if !f.trusts(c.AppID) {
			continue
		}
		if c.Conclusion == "success" {
			out.Passed = append(out.Passed, c.Name)
		}
	}
	return out
}

// scenariosMoved is a last look like reviewsMoved: a scenario that lost its pass since it was
// judged, or that is new, stops the merge. The entry is taken back and the head is judged again.
// A scenario that changes later finds the merge started. proof is nil when none is asked for.
func (a *Activity) scenariosMoved(ctx context.Context, t *taskmodel.Task, entry *model.AutoMerge, proof *taskmodel.HeadChecks) (bool, error) {
	if proof == nil {
		return false, nil
	}
	now, err := a.Tasks.Get(ctx, t.ID)
	if err == nil && len(now.ProofBeforeMerge(proof).Open) == 0 {
		return false, nil
	}
	if err != nil {
		err = fmt.Errorf("read the scenarios once more: %w", err)
	}
	if terr := a.takeBack(context.WithoutCancel(ctx), t, entry); terr != nil {
		return true, terr
	}
	return true, err
}

// openGroup are the open scenarios with one reason.
type openGroup struct {
	why string
	ids []string
}

type openGroups []openGroup

// grouped puts the open scenarios with the same full reason together: "S1 failed" and
// "S2 failed" are "failed" with S1 and S2.
func grouped(open []string) openGroups {
	var out openGroups
	for _, o := range open {
		id, why, _ := strings.Cut(o, " ")
		i := slices.IndexFunc(out, func(g openGroup) bool { return g.why == why })
		if i < 0 {
			i = len(out)
			out = append(out, openGroup{why: why})
		}
		out[i].ids = append(out[i].ids, id)
	}
	return out
}

// text names every id, whatever short does to the reasons; nil leaves them whole.
func (gs openGroups) text(short func(string) string) string {
	parts := make([]string, 0, len(gs))
	for _, g := range gs {
		why := g.why
		if short != nil {
			why = short(why)
		}
		parts = append(parts, why+": "+strings.Join(g.ids, ", "))
	}
	return strings.Join(parts, "; ")
}

// shortWhy keeps one reason short on the card. The name of a check in it can be long, so the
// middle goes and " on this commit" stays.
func shortWhy(why string) string {
	if r := []rune(why); len(r) > 80 {
		return string(r[:62]) + "…" + string(r[len(r)-17:])
	}
	return why
}
