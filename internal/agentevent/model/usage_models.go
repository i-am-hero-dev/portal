package model

import "sort"

// modelSums adds up token use per model; fast mode is kept apart, because it
// is priced apart.
type modelSums map[modelKey]*ModelTokens

type modelKey struct {
	model string
	fast  bool
}

func (s modelSums) add(m *ModelTokens) {
	k := modelKey{m.Model, m.Fast}
	sum := s[k]
	if sum == nil {
		sum = &ModelTokens{Model: m.Model, Fast: m.Fast}
		s[k] = sum
	}
	sum.add(m.Tokens)
	sum.Answers += m.Answers
	sum.USD += m.USD
	sum.Priced = sum.Priced || m.Priced
}

// list returns the sums, biggest output first; the order is always the same
// for the same sums, so a stored list can be compared.
func (s modelSums) list() []ModelTokens {
	if len(s) == 0 {
		return nil
	}
	out := make([]ModelTokens, 0, len(s))
	for _, m := range s {
		out = append(out, *m)
	}
	sort.Slice(out, func(i, j int) bool {
		a, b := &out[i], &out[j]
		if a.Out != b.Out {
			return a.Out > b.Out
		}
		if a.Model != b.Model {
			return a.Model < b.Model
		}
		return !a.Fast && b.Fast
	})
	return out
}

// answerTokens is one answer as a sum of one. It is priced per answer, not per
// sum: a model can have a second rate card for long prompts.
func answerTokens(u *UsageEntry) ModelTokens {
	usd, priced := priceOf(u)
	return ModelTokens{Model: u.Model, Fast: u.Fast, Tokens: u.Tokens, Answers: 1, USD: usd, Priced: priced}
}

// SetModels fills the sums of t (Models, USD, UnpricedAnswers) from stored
// parts, which may name a model several times.
func (t *TaskUsage) SetModels(parts []ModelTokens) {
	sums := modelSums{}
	for i := range parts {
		sums.add(&parts[i])
	}
	t.setSums(sums)
}

func (t *TaskUsage) setSums(sums modelSums) {
	t.Models, t.USD, t.UnpricedAnswers = sums.list(), 0, 0
	for i := range t.Models {
		m := &t.Models[i]
		t.USD += m.USD
		// Whether a model has a price depends on its name and mode only, so
		// all its answers have one or none has.
		if !m.Priced {
			t.UnpricedAnswers += m.Answers
		}
	}
}
