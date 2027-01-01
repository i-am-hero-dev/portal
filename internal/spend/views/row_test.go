package views

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	eventmodel "iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/spend/model"
)

func render(t *testing.T, s *model.Spend) string {
	t.Helper()
	var b bytes.Buffer
	require.NoError(t, Row(&RowView{TaskID: "abc", ProjectID: "p1", Spend: s}).Render(context.Background(), &b))
	return b.String()
}

func TestRow_ShowsTotalAndParts(t *testing.T) {
	out := render(t, &model.Spend{
		RunCount: 2, Runs: runnermodel.RunCost{USD: 3.1},
		Sessions: eventmodel.TaskUsage{Sessions: 1, USD: 9.3, Models: []eventmodel.ModelTokens{
			{Model: "claude-opus-5-5-20261101", Tokens: eventmodel.Tokens{In: 12, Out: 45_000, CacheRead: 1_600_000}, USD: 9.3, Priced: true},
		}},
	})
	assert.Contains(t, out, "$12.40")
	assert.Contains(t, out, "runs $3.10 (2)")
	assert.Contains(t, out, "sessions $9.30 (1)")
	assert.Contains(t, out, "1.6M")
	assert.Contains(t, out, ">opus-5-5<", "the short id fits a phone")
	assert.Contains(t, out, `title="claude-opus-5-5-20261101"`, "the full id stays in the title")
	assert.Contains(t, out, `id="task-spend"`)
	assert.NotContains(t, out, "hidden")
}

func TestRow_PartialAndEmpty(t *testing.T) {
	out := render(t, &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 1, Unknown: 1}})
	assert.Contains(t, out, ">no price<", "$0 would read as free")
	assert.Contains(t, out, "sessions no price (1)")
	assert.NotContains(t, out, "some usage has no price", "the total says it")
	assert.Contains(t, out, "1 session from a hook that sends no usage")

	mixed := render(t, &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 2, USD: 1.5, UnpricedAnswers: 3}})
	assert.Contains(t, mixed, "≥ $1.50")
	assert.Contains(t, mixed, "sessions $1.50 (2)")
	assert.Contains(t, mixed, "some usage has no price")
	assert.Contains(t, mixed, "3 answers of a model missing from the price table")

	empty := render(t, &model.Spend{})
	assert.Contains(t, empty, "hidden", "nothing ran: the root stays, hidden, so a later run can show it")
}

func TestRow_EscapesTheModelName(t *testing.T) {
	// The model name comes from the hook on the owner's machine.
	out := render(t, &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 1, Models: []eventmodel.ModelTokens{
		{Model: `<img src=x onerror=alert(1)><script>x</script>`},
	}}})
	assert.NotContains(t, out, "<img src=x")
	assert.NotContains(t, out, "<script>x")
	assert.Contains(t, out, "no price")
}

func TestMoneyAndTokens(t *testing.T) {
	assert.Equal(t, "$0", Money(0))
	assert.Equal(t, "<$0.01", Money(0.004))
	assert.Equal(t, "$1.50", Money(1.5))
	assert.Equal(t, "950", Tokens(950))
	assert.Equal(t, "12.3K", Tokens(12_300))
	assert.Equal(t, "1.6M", Tokens(1_600_000))
}

// Work the waiter has not summed yet is named as that, not as work without a
// price, and the row listens for the sums.
func TestRow_NotSummedYet(t *testing.T) {
	out := render(t, &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 1, Unsummed: 1}})
	assert.Contains(t, out, ">not summed yet<")
	assert.Contains(t, out, "sessions pending (1)")
	assert.NotContains(t, out, "no price<")
	assert.Contains(t, out, "1 session whose newest answers are not summed yet")
	assert.Contains(t, out, "spend-changed-p1 from:body")

	mixed := render(t, &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 2, Unsummed: 1, UnpricedAnswers: 14}})
	assert.Contains(t, mixed, ">no price<")
	assert.Contains(t, mixed, "sums pending", "a price may still come")

	some := render(t, &model.Spend{Sessions: eventmodel.TaskUsage{Sessions: 2, Unsummed: 1, USD: 1.5}})
	assert.Contains(t, some, "≥ $1.50")
	assert.Contains(t, some, "sums pending")
	assert.NotContains(t, some, "some usage has no price")
}

func TestRow_ReviewsToday(t *testing.T) {
	s := &model.Spend{RunCount: 5, Runs: runnermodel.RunCost{USD: 2.12}, ReviewsToday: model.ReviewSpend{USD: 2.12, Count: 5}}
	assert.Contains(t, render(t, s), "runs $2.12 (5) · sessions $0 (0) · of runs, reviews today $2.12 (5)")
	s.ReviewsToday.Unknown = 1
	assert.Contains(t, render(t, s), "reviews today ≥ $2.12 (5)")
	s.ReviewsToday.USD = 0
	assert.Contains(t, render(t, s), "reviews today no price (5)")
	assert.NotContains(t, render(t, &model.Spend{RunCount: 5}), "reviews today $")
}
