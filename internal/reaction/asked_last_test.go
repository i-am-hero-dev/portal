package reaction

import (
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// One session was asked more than once and all of it is over: a verdict without the id
// answers what was asked last, wherever that is stored.
func TestRequestTo_WhatWasAskedLast(t *testing.T) {
	at := func(minute int) Attempt {
		return Attempt{RunID: bson.NewObjectID(), Session: "codex-a", Problem: "no verdict", StartedAt: time.Date(2026, 12, 30, 9, minute, 0, 0, time.UTC)}
	}
	first, last := at(1), at(5)
	last.Cancelled = true
	other := at(9)
	other.Session = "codex-b"
	open := at(0)
	open.Problem = ""
	for name, rs := range map[string][]Record{
		"twice for one commit":                      {{Attempts: []Attempt{first, last}}},
		"for the older commit again":                {{Attempts: []Attempt{first}}, {Attempts: []Attempt{last}}},
		"put aside when the older one counts again": {{Attempts: []Attempt{first}}, {Attempts: []Attempt{other}, Earlier: []Attempt{last}}},
		"put aside, and asked again before that":    {{Earlier: []Attempt{first, last}, Attempts: []Attempt{other}}},
	} {
		for i := range rs {
			rs[i].State = StateRequested
		}
		for range 2 { // in whatever order the records come
			q, several := RequestTo(rs, "codex-a")
			require.NotNil(t, q, name)
			assert.False(t, several, name)
			assert.Equal(t, last.RunID, q.ID, name)
			assert.True(t, q.Cancelled && !q.Open, name)

			q, several = RequestTo(append(slices.Clone(rs), Record{State: StateRequested, Attempts: []Attempt{open}}), "codex-a")
			assert.False(t, several, name)
			assert.Equal(t, open.RunID, q.ID, "%s: one that is open comes first", name)
			slices.Reverse(rs)
		}
	}
}

// Two were asked at the same time, or the time was not stored.
func TestRequestTo_AskedAtTheSameTime(t *testing.T) {
	for name, at := range map[string]time.Time{"not stored": {}, "the same": time.Date(2026, 12, 30, 9, 0, 0, 0, time.UTC)} {
		first := Attempt{RunID: bson.NewObjectID(), Session: "codex-a", Problem: "no verdict", StartedAt: at}
		last := Attempt{RunID: bson.NewObjectID(), Session: "codex-a", Problem: "ended", Cancelled: true, StartedAt: at}
		for order, rs := range map[string][]Record{
			"the last of one record":             {{Attempts: []Attempt{first, last}}},
			"the last of those put aside":        {{Earlier: []Attempt{first, last}}},
			"before one that was put aside":      {{Earlier: []Attempt{first}, Attempts: []Attempt{last}}},
			"also of a newer record":             {{Earlier: []Attempt{first}}, {Attempts: []Attempt{last}}},
			"the newest record, they come first": {{Attempts: []Attempt{last}}, {Attempts: []Attempt{first}}},
		} {
			q, several := RequestTo(rs, "codex-a")
			require.NotNil(t, q)
			assert.False(t, several)
			assert.Equal(t, last.RunID, q.ID, "%s: %s", name, order)
		}
	}
}
