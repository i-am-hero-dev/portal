package automerge

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/logctx"
)

// decide takes the pull request through every condition of a merge, in the order of the
// model.Gate names, and keeps what each of them said for the task page. began is when the
// look began to read the pull request.
func (a *Activity) decide(ctx context.Context, repo Repo, in Input, t *taskmodel.Task, rec *model.Delivery, f *Facts, pr *PRState, began time.Time) (Decision, []Check, error) {
	checks, total, err := repo.CheckRuns(ctx, pr.HeadSHA)
	if err != nil {
		return Decision{}, nil, unreadable("read checks", err)
	}
	if slices.ContainsFunc(checks, func(c Check) bool { return c.red() || len(f.Reran) > 0 }) { //nolint:gocritic // small rows
		_, all, err := a.ofPR(ctx, t, in)
		if err != nil {
			return Decision{}, nil, err
		}
		f.Reran = nil
		for i := range all {
			f.Reran = append(f.Reran, rerunsOf(&all[i], in)...)
		}
	}
	f.runs = runsOfHead(ctx, repo, pr, checks, f)
	if err = a.sayReruns(ctx, t, f, checks); err != nil {
		return Decision{}, nil, err
	}
	first, err := a.judgeHead(ctx, repo, in, t, rec, f, pr, checks, total)
	if err != nil {
		return Decision{}, nil, err
	}
	if first.Action == ActionFail && !first.Conflict && pr.computing() { // a conflict comes before a red check
		first = Decision{Action: ActionWait, pull: true, Reason: mergeableWait}
	}
	tier, err := a.tierGate(ctx, in, t, rec, f, pr, first)
	if err != nil {
		return Decision{}, nil, err
	}
	reviewed, err := a.reviewGate(ctx, in, t, pr, tier)
	if err != nil {
		return Decision{}, nil, err
	}
	d, scenarios, err := a.scenarioGate(ctx, t, f, pr, checks, reviewed)
	if err != nil {
		return Decision{}, nil, err
	}
	if d.Action != ActionIgnore {
		ci := gateOfChecks(&first, f, f.counted(pr, checks), in)
		if first.Action == ActionStartCI {
			ci.Reason = startReason(f, pr.CI.Check, d.Action == ActionStartCI)
		}
		head, tierReviews := gateOfReviews(&tier, &reviewed, pr.HeadSHA)
		a.keepGate(ctx, in, t, &model.MergeGate{SHA: in.SHA, At: began, Build: pr.CI.Check, BuildKnown: pr.RulesProblem == "", Built: f.built(pr, checks), Checks: []model.GateCheck{
			gateOfPull(&first, pr, in), ci, gateOfTier(&first, &tier), head, tierReviews, scenarios,
		}})
	}
	return d, checks, nil
}

// keepGate stores what the look found, for the page and the orchestrator: a failure is logged, the
// next look stores it.
func (a *Activity) keepGate(ctx context.Context, in Input, t *taskmodel.Task, g *model.MergeGate) {
	news := false
	_, _, err := delivery.Change(ctx, a.Records, recordOf(t), func(rec *model.Delivery) (kept bool) {
		kept, news = rec.SetGate(in.Repo, in.PR, g)
		return kept
	})
	if err != nil {
		logctx.L(ctx, a.Log).Warn("automerge: what the look found is not on the task page", zap.String("task", t.Key), zap.Int("pr", in.PR), zap.Error(err))
		return
	}
	if news && a.Changed != nil {
		a.Changed(ctx, t.ID)
	}
}

// pullURL is the page of the pull request on GitHub.
func pullURL(in Input) string { return fmt.Sprintf("https://github.com/%s/pull/%d", in.Repo, in.PR) }

// gateOfPull: the pull request itself, as GitHub reports it, whatever its checks decided.
// d is the decision about it and its checks.
func gateOfPull(d *Decision, pr *PRState, in Input) model.GateCheck {
	c := model.GateCheck{Name: model.GatePull, State: model.GatePassed, Reason: "open, not a draft, no conflict", URL: pullURL(in)}
	switch {
	case d.pull:
		c.State, c.Reason = stateOf(d), truncate(d.Reason)
	case pr.Draft:
		c.State, c.Reason = model.GateHolds, "the PR is a draft"
	case pr.computing():
		c.State, c.Reason = model.GateWaits, mergeableWait
	case pr.MergeableState != "clean" && (d.Action == ActionWait || d.Action == ActionStartCI):
		// GitHub says so of every head whose checks have not ended: it is judged after them.
		c.State, c.Reason = model.GateUnseen, "GitHub says "+pr.MergeableState+", which counts once its checks have ended"
	case pr.MergeableState != "clean":
		c.State, c.Reason = model.GateHolds, "GitHub says "+pr.MergeableState
	case d.Owner != "":
		c.State, c.Reason = model.GateWaits, truncate(d.Owner)
	case d.Session != "":
		c.State, c.Reason = model.GateSession, truncate(d.Session)
	}
	return c
}

// gateOfChecks: the checks of the head. When the decision was about the pull request itself
// (a conflict, GitHub still computing whether it merges), they are shown as they are.
func gateOfChecks(d *Decision, f *Facts, checks []Check, in Input) model.GateCheck {
	c := model.GateCheck{Name: model.GateCI, URL: pullURL(in) + "/checks"} // the log of the red one, when it is known
	switch {
	case d.pull || d.Conflict:
		return checksAsTheyAre(f, checks, in)
	case d.Action == ActionMerge:
		c.State, c.Reason = model.GatePassed, fmt.Sprintf("%d green", len(checks))
	case d.Action == ActionStartCI:
		c.State, c.Reason = model.GateWaits, "they start once the reviews let it be merged"
	default:
		c.State, c.Reason = stateOf(d), truncate(forGate(d.Reason))
		if i := slices.IndexFunc(checks, func(ch Check) bool { return d.Check != "" && ch.Name == d.Check && ch.red() && ch.URL != "" }); i >= 0 { //nolint:gocritic // at most MaxChecks small rows
			c.URL = checks[i].URL
		}
	}
	return c
}

// startReason says where the check stands that a label starts. asking: this look asks for it.
func startReason(f *Facts, check string, asking bool) string {
	switch {
	case !f.labelled.IsZero():
		return fmt.Sprintf("iamhero asks for check %s since %s and GitHub does not show it yet", truncateName(check), f.labelled.UTC().Format("2006-01-02 15:04 UTC"))
	case asking:
		return "iamhero asks for check " + truncateName(check) + " now"
	}
	return "check " + truncateName(check) + " starts once the reviews let it be merged"
}

// checksAsTheyAre says how the checks stand when the decision was about the pull request
// itself. Only every check ended in success, one of them of an allowed app, is green; a red
// one of any app holds, as it does in judgeChecks. The rules on required checks and on the
// check of the label were not reached, so green says only that nothing ended otherwise.
func checksAsTheyAre(f *Facts, checks []Check, in Input) model.GateCheck {
	c := model.GateCheck{Name: model.GateCI, URL: pullURL(in) + "/checks"}
	var running []string
	trusted := false
	for i := range checks {
		ch := &checks[i]
		trusted = trusted || f.trusts(ch.AppID)
		switch {
		case ch.Status != "completed":
			running = append(running, ch.Name)
		case ch.Conclusion != "success":
			c.State, c.Reason = model.GateHolds, "check "+truncateName(ch.Name)+" ended "+ch.Conclusion
			if ch.URL != "" {
				c.URL = ch.URL
			}
			return c
		}
	}
	switch {
	case len(running) > 0:
		c.State, c.Reason = model.GateWaits, stillRun(running)
	case !trusted:
		c.State, c.Reason = model.GateWaits, "no check of an allowed app reported yet"
	default:
		c.State, c.Reason = model.GatePassed, fmt.Sprintf("all %d ended in success", len(checks))
	}
	return c
}

// stillRun names the checks without a result: one that has no machine yet looks the same as
// one that hangs, so a reader has to see which to look at.
func stillRun(names []string) string {
	names = slices.Clone(names)
	slices.Sort(names)
	names = slices.Compact(names)
	const most = 3 // so that the count is not cut off with the reason
	more := ""
	if n := len(names) - most; n > 0 {
		more = fmt.Sprintf(" and %d more", n)
	}
	names = firstN(names, most)
	for i := range names {
		names[i] = truncateName(names[i])
	}
	return "still running or waiting for a machine: " + strings.Join(names, ", ") + more
}

// truncateName keeps a name that someone else chose short in a reason.
func truncateName(name string) string {
	if r := []rune(name); len(r) > 60 {
		return string(r[:60]) + "…"
	}
	return name
}

// gateOfTier compares the decision before the tier gate with the one after it.
func gateOfTier(before, after *Decision) model.GateCheck {
	c := model.GateCheck{Name: model.GateTier, State: model.GateUnseen}
	switch {
	case before.Action != ActionMerge:
	case after.Action != ActionMerge:
		c.State, c.Reason = stateOf(after), truncate(after.Reason)
	case !after.tierOn:
		c.State, c.Reason = model.GateOff, "tier gates are off or the task has no tier"
	default:
		c.State, c.Reason = model.GatePassed, "the tier lets an agent's pull request merge"
		if before.Session == "" && after.Session != "" {
			c.State, c.Reason = model.GateSession, truncate(after.Session)
		}
	}
	return c
}

// gateOfReviews compares the decision before the review gate with the one after it: the
// review of the head, and the reviews that the tier asks for besides it.
func gateOfReviews(before, after *Decision, sha string) (head, tier model.GateCheck) {
	head = model.GateCheck{Name: model.GateReviews, State: model.GateUnseen}
	tier = model.GateCheck{Name: model.GateTierReviews, State: model.GateUnseen}
	if !slices.Contains([]Action{ActionMerge, ActionStartCI, ActionRerun}, before.Action) {
		return head, tier
	}
	if !after.headOK {
		head.State, head.Reason = stateOf(after), truncate(after.Reason)
		return head, tier
	}
	head.State, head.Reason = model.GatePassed, "a review said ok to "+short(sha)
	if after.Action != before.Action {
		tier.State, tier.Reason = stateOf(after), truncate(after.Reason)
	} else {
		tier.State, tier.Reason = model.GatePassed, "none is open"
	}
	return head, tier
}

// stateOf is the state of the condition that made the decision.
func stateOf(d *Decision) string {
	if d.Action == ActionBlock || d.Action == ActionFail {
		return model.GateHolds
	}
	return model.GateWaits
}
