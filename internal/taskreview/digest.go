package taskreview

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Digest writes the owner's daily note about the reviews of the last day: what
// the reviewer parked, cancelled or proposed a narrower scope for, what was let
// through unchecked,
// what the agent claimed the owner asked for, and what a changed PRD would now
// say. Every verdict is also on its task; the note is the one place to read
// them together, and to catch a verdict worth reversing.
type Digest struct {
	Store SweepStore
	Inbox Inbox
	Log   *zap.Logger
}

// digestWindow is how far back a note looks; a run a day apart leaves no gap.
const digestWindow = 24 * time.Hour

// Run writes one note per tenant that had review activity. It returns how many
// notes were added. A failing tenant is logged and does not stop the others.
func (d *Digest) Run(ctx context.Context) (int, error) {
	now := utc.Now()
	tasks, err := d.Store.PRDReviewedSince(ctx, now.Add(-digestWindow))
	if err != nil {
		return 0, err
	}
	byTenant := map[string][]*taskmodel.Task{}
	for _, t := range tasks {
		byTenant[t.TenantID] = append(byTenant[t.TenantID], t)
	}
	tenants := make([]string, 0, len(byTenant))
	for id := range byTenant {
		tenants = append(tenants, id)
	}
	sort.Strings(tenants)
	added := 0
	for _, id := range tenants {
		text := DigestText(byTenant[id], now)
		if text == "" {
			continue
		}
		tctx := actor.Set(tenant.Set(ctx, id), actor.Actor{ID: "task-review", Type: actor.TypeSystem, Name: "task review"})
		if err = d.Inbox.Add(tctx, "review-digest-"+now.Format("2006-01-02"), text); err != nil {
			logctx.L(tctx, d.Log).Warn("task review digest failed", zap.String("tenant", id), zap.Error(err))
			continue
		}
		added++
	}
	return added, nil
}

// DigestText is the note for one tenant's tasks, or "" when there is nothing
// the owner needs to read (only verdicts that left the task as it was).
func DigestText(tasks []*taskmodel.Task, now time.Time) string {
	sort.Slice(tasks, func(i, j int) bool { return tasks[i].Key < tasks[j].Key })
	var moved, skipped, unavailable, proposals []string
	fits := 0
	since := now.Add(-digestWindow)
	for _, t := range tasks {
		r := t.PRDReview
		if r == nil {
			continue
		}
		if r.At.After(since) {
			switch r.State {
			case taskmodel.PRDReviewFits:
				fits++
			case taskmodel.PRDReviewNotNow, taskmodel.PRDReviewAgainst:
				moved = append(moved, line(t, stateWords(r.State)+": "+r.Reason))
			case taskmodel.PRDReviewPartly:
				moved = append(moved, line(t, "partly fits, a narrower scope is proposed and waits for you: "+r.Reason))
			case taskmodel.PRDReviewUnavailable:
				unavailable = append(unavailable, line(t, r.Reason))
			}
			if r.OwnerAsked != "" {
				skipped = append(skipped, line(t, "the agent says you asked: “"+clip(r.OwnerAsked, 200)+"”"))
			}
		}
		if r.Proposal != nil && r.Proposal.At.After(since) && r.Proposal.Differs(r.State) {
			proposals = append(proposals, line(t, "now "+stateWords(r.State)+"; the new PRD would say "+stateWords(r.Proposal.State)+": "+r.Proposal.Reason))
		}
	}
	if len(moved)+len(skipped)+len(unavailable)+len(proposals) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Task review, last 24 hours (%d fit and stayed as they were).\n", fits)
	section(&b, "Changed by the reviewer (open the task to reverse a verdict)", moved)
	section(&b, "The agent says you asked for them (unverified; they were reviewed like any other)", skipped)
	section(&b, "Let through, the review could not run", unavailable)
	section(&b, "A changed PRD would now say (nothing was moved)", proposals)
	return b.String()
}

func section(b *strings.Builder, title string, lines []string) {
	if len(lines) == 0 {
		return
	}
	b.WriteString("\n" + title + ":\n")
	for _, l := range lines {
		b.WriteString("- " + l + "\n")
	}
}

// line is one task in the note. Titles and reasons come from agents and a
// model, so they are cut short; the inbox renders the note as escaped markdown.
func line(t *taskmodel.Task, what string) string {
	return t.Key + " " + clip(oneLine(t.Title), 80) + " — " + clip(oneLine(what), 300)
}

// oneLine folds whitespace, so agent text cannot start a heading or a list
// item of its own inside the note.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
