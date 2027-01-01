package model

import "time"

// usageHours is how far back SessionTokens keeps the price by hour: enough for
// "today" in any reading of the day.
const usageHours = 48 * time.Hour

// SessionTokens is what a whole session used, summed when its transcript is
// stored: the page that lists sessions must not add up thousands of answers.
type SessionTokens struct {
	// Models is the sum per model, the biggest output first.
	Models []ModelTokens `bson:"models"`
	// Hours is the price by hour, the last usageHours of the session.
	Hours []HourPrice `bson:"hours,omitempty"`
	// Partial: older answers were cut from the upload, the sums are a lower bound.
	Partial bool `bson:"partial,omitempty"`
}

// HourPrice is what the answers of one hour (UTC) cost.
type HourPrice struct {
	Hour time.Time `bson:"hour"`
	USD  float64   `bson:"usd"`
}

// TokensOf sums the usage of a transcript; nil when it carries none.
func TokensOf(t *Transcript) *SessionTokens {
	if !t.UsageKnown {
		return nil
	}
	sums := modelSums{}
	out := &SessionTokens{Partial: t.UsageFrom != nil}
	for i := range t.Usage { // ordered by time (CleanUsage)
		u := &t.Usage[i]
		answer := answerTokens(u)
		sums.add(&answer)
		hour := u.At.UTC().Truncate(time.Hour)
		if !answer.Priced || t.LastAt.Sub(hour) > usageHours {
			continue
		}
		if n := len(out.Hours); n > 0 && out.Hours[n-1].Hour.Equal(hour) {
			out.Hours[n-1].USD += answer.USD
		} else {
			out.Hours = append(out.Hours, HourPrice{Hour: hour, USD: answer.USD})
		}
	}
	out.Models = sums.list()
	return out
}

// Total is every token, read or written.
func (t *Tokens) Total() int64 { return t.In + t.Out + t.CacheRead + t.Cache5m + t.Cache1h }

// Total is the number of tokens of the session.
func (s *SessionTokens) Total() int64 {
	if s == nil {
		return 0
	}
	var n int64
	for i := range s.Models {
		n += s.Models[i].Total()
	}
	return n
}

// Since is the price of the answers from a moment on, by whole hours.
func (s *SessionTokens) Since(from time.Time) float64 {
	if s == nil {
		return 0
	}
	usd := 0.0
	for _, h := range s.Hours {
		if !h.Hour.Before(from) {
			usd += h.USD
		}
	}
	return usd
}
