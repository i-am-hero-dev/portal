// Package notice tells the owner of an orchestrator what needs them. The hub
// and the waiter share it.
package notice

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/assignnotify"
	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/internal/thought"
	thoughtmodel "iamhero.dev/internal/thought/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
)

// Budgets tells of the day budgets: a note in the inbox, which stays until the
// owner removes it, and a push to the devices of the person who saved the
// settings. A push alone reaches nobody who is away from that device.
type Budgets struct {
	Inbox interface {
		Create(ctx context.Context, in *thought.CreateInput) (*thoughtmodel.Thought, error)
	}
	Push    assignnotify.Starter // nil: no push
	BaseURL string
	Log     *zap.Logger
}

// Budget writes the note and then pushes. With the note there the owner is told,
// so a push that fails is not an error. A note that is there from an earlier try is
// left alone, also when the owner removed it.
func (b *Budgets) Budget(ctx context.Context, set *model.Settings, n *orchestrator.BudgetNotice) error {
	head := heading(set, n)
	note := head + "\n" + body(n) + "\n" + b.BaseURL + "/projects/" + set.ProjectID.Hex() + "/settings/orchestrator"
	_, err := b.Inbox.Create(ctx, &thought.CreateInput{ID: n.NoteID(set.ProjectID), Content: note, Source: thoughtmodel.SourceAPI, Tags: []string{thoughtmodel.TagNotice, "orchestrator-budget"}})
	if errors.Is(err, thought.ErrThoughtExists) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("add the budget note: %w", err)
	}
	if b.Push == nil || n.Late == orchestrator.LateDay || n.Late == orchestrator.LateStopped { // on a device it would replace the push of the present
		return nil
	}
	then := next(n)
	if n.Late != "" {
		then = "As of " + clock(n.At) + "."
	}
	kind := assignnotify.KindLimit
	if n.Reviews {
		kind = assignnotify.KindReviewLimit
	}
	if err = b.Push.Start(ctx, assignnotify.Notice{
		Kind: kind, AssigneeID: set.OwnerID, TenantID: tenant.MustGet(ctx), ProjectID: set.ProjectID.Hex(),
		Title: spent(n) + ". " + then, Detail: head,
	}); err != nil {
		logctx.L(ctx, b.Log).Warn("orchestrator: the budget note has no push", zap.String("project_id", set.ProjectID.Hex()), zap.Error(err))
	}
	return nil
}

// heading names the project by the key of its goal.
func heading(set *model.Settings, n *orchestrator.BudgetNotice) string {
	project := set.Goal
	if i := strings.LastIndexByte(project, '-'); i > 0 {
		project = project[:i]
	}
	what := "orchestrator"
	if n.Reviews {
		what = "reviews"
	}
	if n.Used() && n.Late == orchestrator.LateDay {
		return project + ": the day budget of the " + what + " was used up on " + day(n)
	}
	if n.Used() {
		return project + ": " + what + " stopped, the day budget is used up"
	}
	return fmt.Sprintf("%s: %d%% of the day budget of the %s is used", project, int(n.Spent.USD/n.LimitUSD*100), what)
}

func body(n *orchestrator.BudgetNotice) string {
	of := "Today"
	switch n.Late {
	case orchestrator.LateDay:
		of = "On " + day(n)
	case orchestrator.LateStopped, orchestrator.LateHours:
		of = "Until then"
	}
	split := fmt.Sprintf("%s. %s: orchestrator and its runs %.2f USD, reviews %.2f USD.", spent(n), of, n.WorkUSD, n.ReviewsUSD)
	if n.Late == "" {
		return split + "\n" + next(n) + "\nRaise the limit:"
	}
	why := "This warning is from " + clock(n.At) + " and was not confirmed then."
	switch n.Late {
	case orchestrator.LateStopped:
		why += " The limit is reached meanwhile."
	case orchestrator.LateDay:
		why = "This is about " + day(n) + " and was not confirmed on that day. The budget of today is a new one."
	}
	switch {
	case n.RunsOut.IsZero() && !n.Used() && n.Late != orchestrator.LateDay:
		split += fmt.Sprintf("\nThe forecast of %s: it lasts for the day, at %.2f USD an hour.", clock(n.At), n.PerHour)
	case !n.RunsOut.IsZero():
		split += fmt.Sprintf("\nThe forecast of %s: used up at about %s, at %.2f USD an hour.", clock(n.At), clock(n.RunsOut), n.PerHour)
	}
	return why + "\n" + split + "\nRaise the limit:"
}

func day(n *orchestrator.BudgetNotice) string { return n.At.UTC().Format("2 January (UTC)") }

func clock(at time.Time) string { return at.UTC().Format("15:04 UTC") }

func spent(n *orchestrator.BudgetNotice) string {
	return fmt.Sprintf("%.2f of %.2f USD spent", n.Spent.USD, n.LimitUSD)
}

// next says what happens now, or when the budget will be used up.
func next(n *orchestrator.BudgetNotice) string {
	const until = " until 00:00 UTC"
	switch {
	case n.Used() && n.Reviews && n.OtherUsed:
		return "No hosted review starts" + until + ", live ones finish. The orchestrator is stopped too."
	case n.Used() && n.Reviews:
		return "No hosted review starts" + until + ", live ones finish. The orchestrator goes on."
	case n.Used() && n.OtherUsed:
		return "No new run starts" + until + ", live ones finish. Hosted reviews are stopped too."
	case n.Used():
		return "No new run starts" + until + ", live ones finish. Reviews still start."
	case n.RunsOut.IsZero():
		return fmt.Sprintf("At the present rate (%.2f USD an hour) it lasts%s.", n.PerHour, until)
	}
	return fmt.Sprintf("At the present rate (%.2f USD an hour) it is used up at about %s.", n.PerHour, clock(n.RunsOut))
}
