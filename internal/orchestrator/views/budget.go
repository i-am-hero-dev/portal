package views

import (
	"fmt"
	"strconv"

	"github.com/a-h/templ"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
)

// budget is a limit of the day as the card shows it.
type budget struct{ *orchestrator.Budget }

func (v *CardView) daily() budget { return budget{v.Daily()} }

// reviewsStopped: the reviews have a limit of their own and it is used up.
func (v *CardView) reviewsStopped() bool {
	b := v.ReviewBudget()
	return v.Settings.On && b != nil && b.Used()
}

// percent of the money of the day that is spent; over 100 when live runs went on.
func (b budget) percent() int {
	if b.LimitUSD <= 0 {
		return 0
	}
	return int(b.Spent.USD / b.LimitUSD * 100)
}

func (b budget) text() string {
	return fmt.Sprintf("%.2f of %.2f USD spent, %d%%", b.Spent.USD, b.LimitUSD, b.percent())
}

func (b budget) barStyle() templ.SafeCSS {
	colour := "var(--t-orange)"
	switch p := b.percent(); {
	case p >= 100:
		colour = "var(--t-red)"
	case p >= 80:
		colour = "var(--t-h-yellow-t)"
	}
	return templ.SafeCSS("width:" + strconv.Itoa(min(100, b.percent())) + "%;background:" + colour)
}

// note says what the sum leaves out and what the limit does.
func (b budget) note() string {
	what := "At the limit no new run starts until 00:00 UTC, live ones finish."
	switch {
	case b.Reviews && b.Used():
		what = "The limit is reached: no hosted review starts until 00:00 UTC, live ones finish. Open sessions can still review."
	case b.Reviews:
		what = "At the limit no hosted review starts until 00:00 UTC, live ones finish."
	case b.Used(): // also while it is paused, which the status says instead
		what = "The limit is reached: no new run starts until 00:00 UTC, live ones finish."
	}
	return unpriced(&b.Spent) + what
}

// split says who spent it, or that the reviews are not in it.
func (v *CardView) split() string {
	switch {
	case v.Settings.ReviewUSD != nil:
		return "Orchestrator and its runs, without the reviews. "
	case v.Reviews.USD == 0:
		return ""
	}
	return fmt.Sprintf("Orchestrator and its runs %.2f, reviews %.2f. ", v.State.Work.USD, v.Reviews.USD)
}

// unpriced says what the sum leaves out, "" when it is whole.
func unpriced(s *model.Spent) string {
	switch n := s.UnpricedRuns; {
	case n == 1:
		return "Not in the sum: 1 run without a known price. "
	case n > 1:
		return "Not in the sum: " + strconv.Itoa(n) + " runs without a known price. "
	case s.UnpricedTokens > 0:
		return "Not in the sum: work of a model without a known price. "
	}
	return ""
}

// spentUSD is a sum on the settings page.
func spentUSD(s *model.Spent) string {
	out := fmt.Sprintf("%.2f USD", s.USD)
	if s.UnpricedRuns > 0 || s.UnpricedTokens > 0 {
		out = "at least " + out
	}
	return out
}
