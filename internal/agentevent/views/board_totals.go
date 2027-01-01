package views

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/a-h/templ"

	"iamhero.dev/internal/agentevent/model"
	spendviews "iamhero.dev/internal/spend/views"
)

// totals is the panel beside the list, ready to print.
type totals struct {
	Tokens, Cached, Today string
	Models                []modelTotal
	Note                  string
}

type modelTotal struct {
	Name, Full, Tokens, Share, Price string
	Width                            templ.SafeCSS
}

const notKnown = "not known"

// usedText is what one session used: tokens, cached share, price.
func usedText(t *model.SessionTokens) string {
	n := t.Total()
	if n == 0 {
		return "not known: no transcript with token counts came in"
	}
	var u model.TaskUsage
	u.SetModels(t.Models)
	sum := sumTokens(u.Models)
	text := spendviews.Tokens(n) + " tokens · " + cachedShare(&sum) + " of the input from cache · " + spendviews.Money(u.USD)
	if t.Partial || unpriced(t) {
		text += " or more"
	}
	return text
}

// unpriced: the session used a model whose price is not known.
func unpriced(t *model.SessionTokens) bool {
	return slices.ContainsFunc(t.Models, func(m model.ModelTokens) bool { return !m.Priced && m.Total() > 0 }) //nolint:gocritic // a few models
}

func sumTokens(ms []model.ModelTokens) model.Tokens {
	var t model.Tokens
	for i := range ms {
		m := &ms[i]
		t.In, t.Out, t.CacheRead = t.In+m.In, t.Out+m.Out, t.CacheRead+m.CacheRead
		t.Cache5m, t.Cache1h = t.Cache5m+m.Cache5m, t.Cache1h+m.Cache1h
	}
	return t
}

// cachedShare is how much of what the models read came from the cache.
func cachedShare(t *model.Tokens) string {
	read := t.In + t.CacheRead + t.Cache5m + t.Cache1h
	if read == 0 {
		return notKnown
	}
	return percent(t.CacheRead, read)
}

func percent(part, whole int64) string {
	switch p := 100 * float64(part) / float64(whole); {
	case part > 0 && p < 1:
		return "<1%"
	case part < whole && p > 99:
		return ">99%"
	default:
		return fmt.Sprintf("%.0f%%", p)
	}
}

func (v *AllSessionsView) totals() totals {
	day := v.Now.UTC().Truncate(24 * time.Hour)
	var parts []model.ModelTokens
	var missing gaps
	today, less := 0.0, false // less: the price of today leaves something out
	for i := range v.Rows {
		t := v.Rows[i].Tokens
		if t.Total() == 0 || t.Partial || unpriced(t) {
			less = less || !v.Rows[i].LastEventAt.Before(day)
		}
		if t.Total() == 0 {
			missing.silent++
			continue
		}
		parts = append(parts, t.Models...)
		today += t.Since(day)
		if t.Partial {
			missing.partial++
		}
		if unpriced(t) {
			missing.unpriced++
		}
	}
	for _, r := range v.Runs {
		for i := range r.Hosted.Usage {
			parts = append(parts, hostedModel(&r.Hosted.Usage[i]))
		}
		for _, h := range r.Hosted.CostHours {
			if !h.Hour.Before(day) {
				today += h.USD
			}
		}
		if hostedTokens(r) == 0 {
			missing.priceOnly++
		}
		if r.Cost().Unknown > 0 {
			missing.runPrice++
			less = less || !hostedLast(r).Before(day)
		}
	}
	var u model.TaskUsage
	u.SetModels(parts)
	sum := sumTokens(u.Models)
	out := totals{Tokens: spendviews.Tokens(sum.Total()), Cached: cachedShare(&sum), Today: todayText(today, less)}
	for i := range u.Models {
		m := &u.Models[i]
		row := modelTotal{Name: spendviews.ModelLabel(m), Full: m.Model, Tokens: spendviews.Tokens(m.Total()), Price: "no price"}
		if m.Priced {
			row.Price = spendviews.Money(m.USD)
		}
		row.Share = percent(m.Total(), max(1, sum.Total()))
		row.Width = templ.SafeCSS(fmt.Sprintf("flex-grow:%d", max(1, 1000*m.Total()/max(1, sum.Total()))))
		out.Models = append(out.Models, row)
	}
	out.Note = missing.note()
	return out
}

// todayText is the spend of the day; less: some of it is not known.
func todayText(usd float64, less bool) string {
	switch {
	case !less:
		return spendviews.Money(usd)
	case usd == 0:
		return notKnown
	}
	return "at least " + spendviews.Money(usd)
}

// gaps count what the sums leave out.
type gaps struct {
	// silent, partial and unpriced are sessions, priceOnly and runPrice hosted runs.
	silent, partial, unpriced, priceOnly, runPrice int
}

// note says what is missing from the sums.
func (g gaps) note() string {
	var said []string
	add := func(n int, count, what string) {
		if n > 0 {
			said = append(said, count+what)
		}
	}
	add(g.silent, sessionsWord(g.silent), " sent no token counts")
	add(g.partial, sessionsWord(g.partial), " sent only the newest part")
	add(g.unpriced, sessionsWord(g.unpriced), " used a model without a known price")
	add(g.priceOnly, runsWord(g.priceOnly), " without token counts")
	add(g.runPrice, runsWord(g.runPrice), " without a full price")
	note := "Prices are the API list prices, not what a subscription costs."
	if len(said) > 0 {
		note = "The sums are a lower bound: " + strings.Join(said, ", ") + ". " + note
	}
	return note
}

func runsWord(n int) string {
	if n == 1 {
		return "1 hosted run"
	}
	return itoa(n) + " hosted runs"
}

func sessionsWord(n int) string {
	if n == 1 {
		return "1 session"
	}
	return itoa(n) + " sessions"
}
