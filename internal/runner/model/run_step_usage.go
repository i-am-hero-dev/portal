package model

import "regexp"

// StepModel is the token use of one model in a step's agent sessions, as
// the agent CLI reports it in its result event (modelUsage). A step can
// call more than one model (a subagent on a cheaper one), so a step has a
// list; sessions of the same step add up per model.
type StepModel struct {
	Model      string  `bson:"model"                json:"model"`
	In         int64   `bson:"in"                   json:"in"`
	Out        int64   `bson:"out"                  json:"out"`
	CacheRead  int64   `bson:"cacheRead,omitempty"  json:"cacheRead,omitempty"`
	CacheWrite int64   `bson:"cacheWrite,omitempty" json:"cacheWrite,omitempty"`
	USD        float64 `bson:"usd,omitempty"        json:"usd,omitempty"`
}

// Limits on a reported model list: a step uses a handful of models; the
// token bound is far above any session and stops a broken runner from
// storing nonsense.
const (
	maxStepModels    = 10
	maxStepModelToks = int64(1) << 40
)

var stepModelRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:\-\[\]/@]{0,79}$`)

// ValidModels checks a list of models before it is stored.
func ValidModels(ms []StepModel) bool {
	if len(ms) > maxStepModels {
		return false
	}
	for i := range ms {
		m := &ms[i]
		if !stepModelRe.MatchString(m.Model) || m.USD < 0 || m.USD > maxStepCostUSD {
			return false
		}
		for _, n := range []int64{m.In, m.Out, m.CacheRead, m.CacheWrite} {
			if n < 0 || n > maxStepModelToks {
				return false
			}
		}
	}
	return true
}

// SumUSD is the price of all models together.
func SumUSD(ms []StepModel) float64 {
	var usd float64
	for i := range ms {
		usd += ms[i].USD
	}
	return usd
}

// AddModels returns sum with add merged in by model name. It never changes
// sum's backing array, so a copy of a step handed out earlier stays as it
// was.
func AddModels(sum, add []StepModel) []StepModel {
	out := make([]StepModel, len(sum), len(sum)+len(add))
	copy(out, sum)
	for _, a := range add {
		found := false
		for i := range out {
			if out[i].Model == a.Model {
				out[i].In += a.In
				out[i].Out += a.Out
				out[i].CacheRead += a.CacheRead
				out[i].CacheWrite += a.CacheWrite
				out[i].USD += a.USD
				found = true
				break
			}
		}
		if !found {
			out = append(out, a)
		}
	}
	return out
}
