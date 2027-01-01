package model

import (
	"slices"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
)

// openEnd stands for the end of a claim that is still open.
var openEnd = time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC)

// neighbours lists for each claim the claims of its session whose time meets its own: only
// those can share an answer with it. A long session has hundreds of claims, and comparing
// each with every other one costs more than a page has.
func neighbours(bySession map[string][]*Interval) map[bson.ObjectID][]*Interval {
	near := map[bson.ObjectID][]*Interval{}
	for _, session := range bySession {
		var claims []*Interval
		for _, iv := range session {
			if !iv.Review {
				claims = append(claims, iv)
			}
		}
		slices.SortFunc(claims, func(a, b *Interval) int { return first(a).Compare(first(b)) })
		for i, a := range claims {
			end := last(a)
			for _, b := range claims[i+1:] {
				if first(b).After(end) {
					break
				}
				near[a.ID] = append(near[a.ID], b)
				near[b.ID] = append(near[b.ID], a)
			}
		}
	}
	return near
}

// first and last bound the time of a claim, also of one that ended before its From.
func first(iv *Interval) time.Time {
	if iv.To != nil && iv.To.Before(iv.Start()) {
		return *iv.To
	}
	return iv.Start()
}

func last(iv *Interval) time.Time {
	switch {
	case iv.To == nil:
		return openEnd
	case iv.To.Before(iv.Start()):
		return iv.Start()
	}
	return *iv.To
}
