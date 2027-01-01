// Package llmprice turns the token counts of one model answer into US
// dollars. It is the single place that knows model prices, so the date they
// were checked sits next to them and one edit updates every number the
// product shows.
//
// The prices are the first-party API list prices of Anthropic and OpenAI. Work
// done on a subscription (Claude Code on a Max plan, Codex on a ChatGPT plan)
// is not billed per token: there the result is the API-equivalent price, a way
// to compare tasks, not a bill.
package llmprice

import (
	"regexp"
	"strings"
)

// CheckedOn is when the table below was last compared with the published
// prices (platform.claude.com/docs/en/about-claude/pricing and
// developers.openai.com/api/docs/pricing). Update it with every change to the
// table.
const CheckedOn = "2026-12-25"

// A prompt (input + cache reads + cache writes) above this many tokens puts
// the whole answer on the model's higher rate card.
const (
	haikuLongPrompt = 100_000
	gptLongPrompt   = 272_000
)

// fastFactor: fast mode costs twice the standard rate on the models that
// publish a fast price (Fable 5.2 and Mythos 5.2 $16/$80, Opus 5.6 and
// Opus 5.5 $8/$40, Opus 5 $10/$50, and the GPT models of the table, on both
// cards). Any other model in fast mode has no published price.
const fastFactor = 2

// Rate is the price of one million tokens of each kind, in USD. The two cache
// writes are the short and the long one: 5 minutes and 1 hour at Anthropic,
// 30 minutes and 12 hours at OpenAI.
type Rate struct {
	In, Out, CacheRead, Cache5m, Cache1h float64
}

// Tokens are the counts of one model answer.
type Tokens struct {
	In, Out, CacheRead, Cache5m, Cache1h int64
}

// card is one model's prices; long is set for a model with a second card for
// prompts above longAbove tokens.
type card struct {
	std       Rate
	long      *Rate
	longAbove int64
	// fast: the model has a published fast-mode price (fastFactor).
	fast bool
}

// withFast marks a card whose model has a published fast-mode price.
func withFast(c card) card {
	c.fast = true
	return c
}

// rate builds a card from input and output price, the 5-minute and 1-hour
// cache write and the cache read price.
func rate(in, out, w5m, w1h, read float64) card {
	return card{std: Rate{In: in, Out: out, Cache5m: w5m, Cache1h: w1h, CacheRead: read}}
}

// gpt builds the card of a GPT model from its published input, output and
// cached input price. The rest follows from them the same way on every model
// of the table: a cache write costs 1.25x (30 minutes) or 2.5x (12 hours) of
// the input price; a long prompt doubles everything but the output, which
// costs 1.5x.
func gpt(in, out, read float64) card {
	return card{
		std:  Rate{In: in, Out: out, CacheRead: read, Cache5m: 1.25 * in, Cache1h: 2.5 * in},
		long: &Rate{In: 2 * in, Out: 1.5 * out, CacheRead: 2 * read, Cache5m: 2.5 * in, Cache1h: 5 * in}, longAbove: gptLongPrompt,
		fast: true,
	}
}

// table maps a model id (without date suffix or platform prefix) to its
// prices. Claude cache writes are 1.25x (5 minutes) and 2x (1 hour) of the
// input price everywhere; cache reads differ by model and are written out.
// Codex's own "codex-auto-review" has no published price and stays out.
var table = map[string]card{
	"claude-fable-5-2":  withFast(rate(8, 40, 10, 16, 0.20)),
	"claude-mythos-5-2": withFast(rate(8, 40, 10, 16, 0.20)),
	"claude-fable-5-1":  rate(10, 50, 12.5, 20, 0.25),
	"claude-mythos-5-1": rate(10, 50, 12.5, 20, 0.25),
	"claude-fable-5":    rate(10, 50, 12.5, 20, 1),
	"claude-mythos-5":   rate(10, 50, 12.5, 20, 1),
	"claude-opus-5-6":   withFast(rate(4, 20, 5, 8, 0.20)),
	"claude-opus-5-5":   withFast(rate(4, 20, 5, 8, 0.20)),
	"claude-opus-5":     withFast(rate(5, 25, 6.25, 10, 0.50)),
	"claude-opus-4-8":   rate(5, 25, 6.25, 10, 0.50),
	"claude-opus-4-7":   rate(5, 25, 6.25, 10, 0.50),
	"claude-opus-4-6":   rate(5, 25, 6.25, 10, 0.50),
	"claude-opus-4-5":   rate(5, 25, 6.25, 10, 0.50),
	"claude-sonnet-5-6": rate(2, 10, 2.5, 4, 0.10),
	"claude-sonnet-5-5": rate(2, 10, 2.5, 4, 0.10),
	"claude-sonnet-5":   rate(2, 10, 2.5, 4, 0.20),
	"claude-sonnet-4-6": rate(3, 15, 3.75, 6, 0.30),
	"claude-sonnet-4-5": rate(3, 15, 3.75, 6, 0.30),
	"claude-haiku-5-5": {
		std:  Rate{In: 0.10, Out: 0.50, Cache5m: 0.125, Cache1h: 0.20, CacheRead: 0.01},
		long: &Rate{In: 0.50, Out: 2.50, Cache5m: 0.625, Cache1h: 1, CacheRead: 0.05}, longAbove: haikuLongPrompt,
	},
	"claude-haiku-4-5": rate(1, 5, 1.25, 2, 0.10),
	"gpt-6.3-astra":    gpt(8, 40, 0.40),
	"gpt-6.2-sol":      gpt(2, 10, 0.10),
	"gpt-6-luna":       gpt(0.10, 0.50, 0.01),
}

// dateSuffix is the snapshot date some ids carry ("claude-haiku-4-5-20251001").
var dateSuffix = regexp.MustCompile(`-\d{8}$`)

// Normalize reduces a model id as agents report it to the table's form: the
// platform prefix ("anthropic.", "us.anthropic."), a context tag ("[1m]") and
// a snapshot date are dropped.
func Normalize(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	if i := strings.LastIndex(m, "anthropic."); i >= 0 {
		m = m[i+len("anthropic."):]
	}
	if i := strings.Index(m, "["); i >= 0 {
		m = m[:i]
	}
	if i := strings.Index(m, "@"); i >= 0 { // Vertex snapshot form
		m = m[:i]
	}
	return dateSuffix.ReplaceAllString(m, "")
}

// Known reports whether the model has a price.
func Known(model string) bool {
	_, ok := table[Normalize(model)]
	return ok
}

// Cost is the price of one answer in USD; ok is false for a model the table
// does not know, or for fast mode on a model without a published fast
// price, which the caller must show as unknown, never as zero.
func Cost(model string, fast bool, t Tokens) (usd float64, ok bool) {
	c, ok := table[Normalize(model)]
	if !ok || (fast && !c.fast) {
		return 0, false
	}
	r := c.std
	if c.long != nil && t.In+t.CacheRead+t.Cache5m+t.Cache1h > c.longAbove {
		r = *c.long
	}
	usd = (float64(t.In)*r.In + float64(t.Out)*r.Out + float64(t.CacheRead)*r.CacheRead +
		float64(t.Cache5m)*r.Cache5m + float64(t.Cache1h)*r.Cache1h) / 1e6
	if fast {
		usd *= fastFactor
	}
	return usd, true
}
