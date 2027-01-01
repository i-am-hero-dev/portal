package llmprice_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/llmprice"
)

// The numbers are the published ones, written out, so that the factors the
// table is built with are checked too. Order: input, output, cached input,
// 30-minute write, 12-hour write.
func TestCost_GPT(t *testing.T) {
	const million = 1_000_000
	price := func(model string, fast bool, tk llmprice.Tokens) float64 {
		usd, ok := llmprice.Cost(model, fast, tk)
		assert.True(t, ok, model)
		return usd
	}
	for model, want := range map[string]struct{ short, long [5]float64 }{
		"gpt-6.3-astra": {[5]float64{8, 40, 0.40, 10, 20}, [5]float64{16, 60, 0.80, 20, 40}},
		"gpt-6.2-sol":   {[5]float64{2, 10, 0.10, 2.50, 5}, [5]float64{4, 15, 0.20, 5, 10}},
		"gpt-6-luna":    {[5]float64{0.10, 0.50, 0.01, 0.125, 0.25}, [5]float64{0.20, 0.75, 0.02, 0.25, 0.50}},
	} {
		for i, kind := range []func(n int64) llmprice.Tokens{
			func(n int64) llmprice.Tokens { return llmprice.Tokens{In: n} },
			func(n int64) llmprice.Tokens { return llmprice.Tokens{Out: n} },
			func(n int64) llmprice.Tokens { return llmprice.Tokens{CacheRead: n} },
			func(n int64) llmprice.Tokens { return llmprice.Tokens{Cache5m: n} },
			func(n int64) llmprice.Tokens { return llmprice.Tokens{Cache1h: n} },
		} {
			// 100K tokens stay on the short card; output is never part of the prompt.
			assert.InDelta(t, want.short[i]/10, price(model, false, kind(million/10)), 1e-9, "%s short %d", model, i)
			assert.InDelta(t, want.short[i]/5, price(model, true, kind(million/10)), 1e-9, "%s fast %d", model, i)
			if i == 1 {
				continue
			}
			assert.InDelta(t, want.long[i], price(model, false, kind(million)), 1e-9, "%s long %d", model, i)
			assert.InDelta(t, 2*want.long[i], price(model, true, kind(million)), 1e-9, "%s long fast %d", model, i)
		}
		// Above 272,000 input tokens, cached ones included, the output costs more as well.
		at := price(model, false, llmprice.Tokens{CacheRead: 272_000, Out: million})
		assert.InDelta(t, 0.272*want.short[2]+want.short[1], at, 1e-9, model)
		above := price(model, false, llmprice.Tokens{In: 1, CacheRead: 272_000, Out: million})
		assert.InDelta(t, 0.272*want.long[2]+want.long[1], above, 1e-4, model)
	}
	for _, m := range []string{"codex-auto-review", "gpt-6.3", "gpt-6.3-astra-mini"} {
		assert.False(t, llmprice.Known(m), m+" has no published price: unknown, not invented")
	}
}
