package model

import (
	"sort"
	"time"

	"iamhero.dev/pkg/llmprice"
)

// Usage limits. The hook applies the same cap; it is repeated here because
// the server never trusts the client.
const (
	// MaxUsage is how many usage entries one transcript keeps (newest win).
	MaxUsage = 10000
	// maxModelLen bounds a model name ("claude-opus-5-5").
	maxModelLen = 64
	// maxTokens bounds one count: far above any single model answer, so a
	// broken or hostile client cannot overflow a sum.
	maxTokens = 1 << 32
)

// Tokens are the token counts of one model answer, or a sum of them. Cache
// writes are split by lifetime because they are priced differently.
type Tokens struct {
	In        int64 `bson:"in,omitempty" json:"in,omitempty"`
	Out       int64 `bson:"out,omitempty" json:"out,omitempty"`
	CacheRead int64 `bson:"cacheRead,omitempty" json:"cache_read,omitempty"`
	Cache5m   int64 `bson:"cache5m,omitempty" json:"cache_5m,omitempty"`
	Cache1h   int64 `bson:"cache1h,omitempty" json:"cache_1h,omitempty"`
}

// add sums o into t.
func (t *Tokens) add(o Tokens) {
	t.In += o.In
	t.Out += o.Out
	t.CacheRead += o.CacheRead
	t.Cache5m += o.Cache5m
	t.Cache1h += o.Cache1h
}

// UsageEntry is the usage of one model answer in a session: when, which
// model, and its tokens. Only numbers and the model name are stored, never
// text, so it is safe to keep and to sum.
type UsageEntry struct {
	At     time.Time `bson:"at"`
	Model  string    `bson:"model"`
	Tokens `bson:",inline"`
	// Fast marks an answer made in fast mode, which is priced higher.
	Fast bool `bson:"fast,omitempty"`
	// Sidechain marks an answer of a subagent; it still counts for the task.
	Sidechain bool `bson:"sidechain,omitempty"`
}

// UsageInput is one usage entry as the hook sends it.
type UsageInput struct {
	At        string `json:"at"`
	Model     string `json:"model"`
	In        int64  `json:"in"`
	Out       int64  `json:"out"`
	CacheRead int64  `json:"cache_read"`
	Cache5m   int64  `json:"cache_5m"`
	Cache1h   int64  `json:"cache_1h"`
	Fast      bool   `json:"fast,omitempty"`
	Sidechain bool   `json:"sidechain,omitempty"`
}

// count keeps a token count inside 0..maxTokens.
func count(n int64) int64 {
	return min(max(n, 0), maxTokens)
}

// CleanUsage validates the usage entries of an upload: an entry without a
// usable time or model is dropped, counts are bounded, the entries are
// ordered by time and cut to the newest MaxUsage.
func CleanUsage(in []UsageInput) (out []UsageEntry, cut int) {
	out = make([]UsageEntry, 0, len(in))
	for i := range in {
		u := &in[i]
		at, err := time.Parse(time.RFC3339, u.At)
		m := Truncate(u.Model, maxModelLen)
		if err != nil || m == "" {
			continue
		}
		out = append(out, UsageEntry{
			At: at.UTC(), Model: m, Fast: u.Fast, Sidechain: u.Sidechain,
			Tokens: Tokens{
				In: count(u.In), Out: count(u.Out), CacheRead: count(u.CacheRead),
				Cache5m: count(u.Cache5m), Cache1h: count(u.Cache1h),
			},
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	if len(out) > MaxUsage {
		cut = len(out) - MaxUsage
		out = out[cut:]
	}
	return out, cut
}

// ModelTokens is the token sum of one model (fast mode apart, since it is
// priced apart).
type ModelTokens struct {
	Model  string `bson:"model" json:"model"`
	Fast   bool   `bson:"fast,omitempty" json:"fast,omitempty"`
	Tokens `bson:",inline" json:",inline"`
	// Answers is how many model answers were summed.
	Answers int `bson:"answers" json:"answers"`
	// USD is the API-list price of these answers; Priced is false when the
	// model has no price in pkg/llmprice (then USD is 0 and means unknown).
	USD    float64 `bson:"usd,omitempty" json:"usd"`
	Priced bool    `bson:"priced,omitempty" json:"priced"`
}

// TaskUsage is the token use of a task's share of its sessions.
type TaskUsage struct {
	// Models is the sum per model, biggest output first.
	Models []ModelTokens `json:"models"`
	// Sessions is how many linked sessions were looked at.
	Sessions int `json:"sessions"`
	// Unknown counts linked sessions whose usage the hub does not have (an
	// older hook sent none). When it is above zero the sums are a lower
	// bound, never the whole.
	Unknown int `json:"unknown"`
	// USD is the price of every answer whose model has one; UnpricedAnswers
	// counts the answers left out of it because their model has none.
	USD             float64 `json:"usd"`
	UnpricedAnswers int     `json:"unpriced_answers"`
	// Unsummed counts sessions whose answers are not in the sums yet: the
	// waiter adds them within a minute. Like Unknown it makes the sums a
	// lower bound.
	Unsummed int `json:"unsummed,omitempty"`
	// Uploads is the last upload of each session that sent usage, by its id.
	Uploads map[string]time.Time `json:"-"`
	// Idle are those of them that ended their last upload before the task
	// began: there is nothing to sum for the task yet.
	Idle map[string]bool `json:"-"`
}

// priceOf is the price of one answer, through pkg/llmprice.
func priceOf(u *UsageEntry) (float64, bool) {
	return llmprice.Cost(u.Model, u.Fast, llmprice.Tokens{
		In: u.In, Out: u.Out, CacheRead: u.CacheRead, Cache5m: u.Cache5m, Cache1h: u.Cache1h,
	})
}

// SessionUsage is what SumTaskUsage needs of one session.
type SessionUsage struct {
	SessionID string
	// Known is false when the session's transcript carries no usage at all.
	Known bool
	Usage []UsageEntry
	// From, Through and LastAt say which part of the session the usage
	// covers (see Transcript.UsageFrom, UsageThrough, LastAt).
	From, Through *time.Time
	LastAt        time.Time
	// UpdatedAt is when the hub got the last upload.
	UpdatedAt time.Time
}

// SumTaskUsage sums the usage entries of the sessions that fall inside the
// task's intervals. ivs are the task's intervals (of any of the sessions); a
// session without an interval adds nothing.
func SumTaskUsage(sessions []SessionUsage, ivs []Interval) TaskUsage {
	bySession := map[string][]Interval{}
	for _, iv := range ivs {
		bySession[iv.SessionID] = append(bySession[iv.SessionID], iv)
	}
	sums := modelSums{}
	var res TaskUsage
	for i := range sessions {
		s := &sessions[i]
		mine := bySession[s.SessionID]
		if len(mine) == 0 {
			continue
		}
		res.Sessions++
		if !s.Known {
			res.Unknown++
			continue
		}
		if res.Uploads == nil {
			res.Uploads, res.Idle = map[string]time.Time{}, map[string]bool{}
		}
		res.Uploads[s.SessionID] = s.UpdatedAt
		if s.endsBefore(mine) {
			res.Idle[s.SessionID] = true
		}
		// Part of the task's time has no usage (answers cut by the cap, or
		// uploaded later by a hook that sends none): what is known is still
		// summed, and the session is counted unknown so the sum reads as a
		// lower bound.
		if s.uncovered(mine) {
			res.Unknown++
		}
		for j := range s.Usage {
			u := &s.Usage[j]
			if !coveredBy(u.At, mine) {
				continue
			}
			answer := answerTokens(u)
			sums.add(&answer)
		}
	}
	res.setSums(sums)
	return res
}

// coveredBy reports whether at falls inside any of the intervals.
func coveredBy(at time.Time, ivs []Interval) bool {
	for k := range ivs {
		if ivs[k].Covers(at) {
			return true
		}
	}
	return false
}
