package search

import (
	"slices"
	"strings"
	"unicode"

	taskmodel "iamhero.dev/internal/task/model"
)

// Bonuses on top of the text score for structural ties between two tasks.
const (
	bonusSharedLink = 6.0 // the same PR, transcript or doc: almost surely related
	bonusSharedTag  = 1.0 // per shared tag pair ("person:sasha", "client:acme")
	bonusFamily     = 2.0 // parent/subtask or siblings under one parent
	// relatedQueryWords caps how many title+description words build the query,
	// so a long description does not match everything.
	relatedQueryWords = 30
	// MinRelatedScore drops weak matches.
	MinRelatedScore = 3.0
	// minSharedWords: one shared word ("створення") is a coincidence, not a
	// relation, unless a link, tag or parent ties the tasks too.
	minSharedWords = 2
)

// Related returns up to limit tasks most related to t from pool (t itself is
// skipped). The text part reuses Rank with t's own title and the first words
// of its description as the query; shared links, tags and parent add bonuses.
func Related(t *taskmodel.Task, pool []*taskmodel.Task, limit int) []Hit {
	if t == nil || limit <= 0 {
		return nil
	}
	others := make([]*taskmodel.Task, 0, len(pool))
	for _, o := range pool {
		if o.ID != t.ID {
			others = append(others, o)
		}
	}
	// Bare numbers ("#98", "2026") match ids and dates, not topics.
	var words []string
	for _, w := range tokenize(t.Title + " " + t.Description) {
		if strings.IndexFunc(w, unicode.IsLetter) >= 0 {
			words = append(words, w)
		}
	}
	if len(words) > relatedQueryWords {
		words = words[:relatedQueryWords]
	}
	byID := map[string]*Hit{}
	for _, h := range rankTasks(strings.Join(words, " "), others, len(others), false) {
		byID[h.Task.ID.Hex()] = &h
	}
	var hits []Hit
	for _, o := range others {
		score := structural(t, o)
		if h, ok := byID[o.ID.Hex()]; ok && (h.Matched >= minSharedWords || score > 0) {
			score += h.Score
		}
		if score >= MinRelatedScore {
			hits = append(hits, Hit{Task: o, Score: round2(score)})
		}
	}
	sortHits(hits)
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// structural scores shared links, tags and parent between two tasks.
func structural(a, b *taskmodel.Task) float64 {
	score := 0.0
	for _, la := range a.Links {
		if la.Key == "" {
			continue
		}
		if slices.ContainsFunc(b.Links, func(lb taskmodel.Link) bool { return lb.Key == la.Key }) {
			score += bonusSharedLink
		}
	}
	for _, ta := range a.Tags {
		if slices.Contains(b.Tags, ta) {
			score += bonusSharedTag
		}
	}
	switch {
	case a.ParentTaskID != nil && b.ID == *a.ParentTaskID,
		b.ParentTaskID != nil && a.ID == *b.ParentTaskID,
		a.ParentTaskID != nil && b.ParentTaskID != nil && *a.ParentTaskID == *b.ParentTaskID:
		score += bonusFamily
	}
	return score
}
