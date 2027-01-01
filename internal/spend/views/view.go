// Package views renders the spend row of the task page.
package views

import (
	"fmt"
	"strings"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/spend/model"
	"iamhero.dev/pkg/llmprice"
)

// RowView is the data of the spend row.
type RowView struct {
	TaskID    string
	ProjectID string
	Spend     *model.Spend
}

// URL is the fragment's own address (refresh).
func (v *RowView) URL() string { return "/tasks/" + v.TaskID + "/spend" }

// triggers refreshes the spend row on run pushes, when the waiter stored new
// session spend of the project, on reconnect, and on a freshness click.
func (v *RowView) triggers() string {
	return "fresh-refresh, run-changed-" + v.TaskID + " from:body, task-panel-spend-" + v.TaskID + " from:body, task-changed-" + v.TaskID + " from:body, task-changed from:body, spend-changed-" + v.ProjectID + " from:body, spend-changed from:body, poll-offline-5m from:body"
}

// helpID is unique per task so two rows on one page never share a dialog.
func (v *RowView) helpID() string { return "spend-help-" + v.TaskID }

// noPrice stands where a sum has nothing priced in it: "$0" would read as free.
const noPrice = "no price"

// notSummed stands there while the waiter has not summed the sessions yet.
const notSummed = "not summed yet"

// total is "$12.40", with "≥" when some part has no price, and "no price"
// when none has.
func (v *RowView) total() string {
	switch {
	case v.nothingPriced() && v.onlyUnsummed():
		return notSummed
	case v.nothingPriced():
		return noPrice
	case v.Spend.Partial():
		return "≥ " + Money(v.Spend.TotalUSD())
	}
	return Money(v.Spend.TotalUSD())
}

// nothingPriced: work was done and none of it has a price.
func (v *RowView) nothingPriced() bool { return v.Spend.Partial() && v.Spend.TotalUSD() == 0 }

// onlyUnsummed: the one thing missing is what the waiter adds within a minute.
func (v *RowView) onlyUnsummed() bool {
	return v.Spend.Sessions.Unsummed > 0 && len(v.gaps()) == 1
}

func (v *RowView) runsPart() string {
	if v.Spend.RunsCapped {
		// Only the newest runs were summed: "(500+)" says there are more.
		return fmt.Sprintf("runs %s (%d+)", Money(v.Spend.Runs.USD), v.Spend.RunCount)
	}
	return fmt.Sprintf("runs %s (%d)", Money(v.Spend.Runs.USD), v.Spend.RunCount)
}

// reviewsPart is today's part of the runs that reviewed the task, "" without one.
func (v *RowView) reviewsPart() string {
	r := v.Spend.ReviewsToday
	if r.Count == 0 {
		return ""
	}
	usd := Money(r.USD)
	switch {
	case r.Unknown > 0 && r.USD == 0:
		usd = noPrice
	case r.Unknown > 0:
		usd = "≥ " + usd
	}
	return fmt.Sprintf(" · of runs, reviews today %s (%d)", usd, r.Count)
}

func (v *RowView) sessionsPart() string {
	u := v.Spend.Sessions
	usd := Money(u.USD)
	if u.USD == 0 && u.Unsummed > 0 && u.Unknown == 0 && u.UnpricedAnswers == 0 {
		usd = "pending"
	} else if u.USD == 0 && (u.Unknown > 0 || u.UnpricedAnswers > 0) {
		usd = noPrice
	}
	return fmt.Sprintf("sessions %s (%d)", usd, u.Sessions)
}

// plural is "1 step" / "2 steps".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// gaps lists what has no price, for the help sheet; empty when all is priced.
func (v *RowView) gaps() []string {
	var out []string
	if n := v.Spend.Runs.Unknown; n > 0 {
		out = append(out, plural(n, "run step or session", "run steps or sessions")+" without a full price (killed, run on Codex, an older runner, or a session from before iamhero added up its turns)")
	}
	if n := v.Spend.Sessions.Unknown; n > 0 {
		out = append(out, plural(n, "session", "sessions")+" from a hook that sends no usage")
	}
	if n := v.Spend.Sessions.Unsummed; n > 0 {
		out = append(out, plural(n, "session", "sessions")+" whose newest answers are not summed yet (usually done within a minute)")
	}
	if n := v.Spend.Sessions.UnpricedAnswers; n > 0 {
		out = append(out, plural(n, "answer", "answers")+" of a model missing from the price table")
	}
	return out
}

// gapNote is the short row note; empty when all is priced, and when the total
// itself says all there is to say.
func (v *RowView) gapNote() string {
	switch {
	case len(v.gaps()) == 0 || v.nothingPriced() && (v.onlyUnsummed() || v.Spend.Sessions.Unsummed == 0):
		return ""
	case v.onlyUnsummed() || v.nothingPriced():
		return "sums pending" // the total may still get a price
	}
	return "some usage has no price"
}

// models are the per-model rows of the help sheet.
func (v *RowView) models() []eventmodel.ModelTokens { return v.Spend.Sessions.Models }

// money formats dollars for a glance: two decimals, "<$0.01" for crumbs.
func Money(usd float64) string {
	switch {
	case usd == 0:
		return "$0"
	case usd < 0.01:
		return "<$0.01"
	default:
		return fmt.Sprintf("$%.2f", usd)
	}
}

// tokens formats a count as 950, 12.3K or 1.6M.
func Tokens(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}

// modelLabel names the model, with "fast" for fast mode.
// The id is shortened (no "claude-" prefix, no date) so it fits a phone
// screen; the full id stays in the cell's title.
func ModelLabel(m *eventmodel.ModelTokens) string {
	name := strings.TrimPrefix(llmprice.Normalize(m.Model), "claude-")
	if m.Fast {
		return name + " · fast"
	}
	return name
}

// modelPrice is the price of the model's answers, or "no price".
func modelPrice(m *eventmodel.ModelTokens) string {
	if !m.Priced {
		return noPrice
	}
	return Money(m.USD)
}

// pricesChecked is the date of the price table.
func pricesChecked() string { return llmprice.CheckedOn }
