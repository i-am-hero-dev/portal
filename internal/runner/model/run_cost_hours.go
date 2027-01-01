package model

import "time"

// HourCost is what one run cost in one hour (UTC).
type HourCost struct {
	Hour time.Time `bson:"hour"`
	USD  float64   `bson:"usd"`
	// UnpricedTokens counts the tokens of finished steps without a price.
	UnpricedTokens int64 `bson:"unpricedTokens,omitempty"`
}

// addHour adds c to the entry of its hour, in a new list.
func addHour(sum []HourCost, c HourCost) []HourCost {
	c.Hour = c.Hour.UTC().Truncate(time.Hour)
	out := append([]HourCost(nil), sum...)
	for i := range out {
		if out[i].Hour.Equal(c.Hour) {
			out[i].USD += c.USD
			out[i].UnpricedTokens += c.UnpricedTokens
			return out
		}
	}
	return append(out, c)
}

// CostHours splits Cost by hour: a step counts in the hour it ended (or
// started, while it runs), a hosted turn in the hour it ended. The part of a
// hosted price that has no hour, from before the hub kept them, counts in the
// hour the run was created. The hours add up to Cost().USD.
func (r *Run) CostHours() []HourCost {
	var out []HourCost
	steps := false
	for i := range r.Steps {
		s := &r.Steps[i]
		if !agentSteps[s.Name] {
			continue
		}
		steps = true
		c := HourCost{Hour: s.StartedAt}
		if s.EndedAt != nil {
			c.Hour = *s.EndedAt
		}
		switch {
		case s.CostUSD != nil:
			c.USD = *s.CostUSD
		case s.Status != StepRunning:
			for _, m := range s.Models {
				c.UnpricedTokens += m.In + m.Out + m.CacheRead + m.CacheWrite
			}
		}
		if c.USD > 0 || c.UnpricedTokens > 0 {
			out = addHour(out, c)
		}
	}
	if steps || r.SessionHigh == 0 {
		return out
	}
	rest := r.Hosted.CostUSD
	for _, h := range r.Hosted.CostHours {
		out = addHour(out, h)
		rest -= h.USD
	}
	if rest > 1e-9 {
		out = addHour(out, HourCost{Hour: r.CreatedAt, USD: rest})
	}
	return out
}

// CostChangedAt is when the run or its price was last written.
func (r *Run) CostChangedAt() time.Time {
	if r.Hosted.CostAt != nil && r.Hosted.CostAt.After(r.UpdatedAt) {
		return *r.Hosted.CostAt
	}
	return r.UpdatedAt
}
