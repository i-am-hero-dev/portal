package model_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/task/model"
)

func TestClaimSpans(t *testing.T) {
	const one, two, other = "tok#codex-1", "tok#codex-12", "tok2#s2"
	at := func(min int) time.Time { return time.Date(2026, 12, 1, 12, min, 0, 0, time.UTC) }
	claimed := func(id string, min int) model.ClaimEvent {
		return model.ClaimEvent{Action: model.ClaimActionClaimed, ByID: id, At: at(min)}
	}
	released := func(by, holder string, min int) model.ClaimEvent {
		return model.ClaimEvent{Action: model.ClaimActionReleased, ByID: by, HolderID: holder, At: at(min)}
	}
	span := func(id string, from, to int, own bool) model.ClaimSpan {
		return model.ClaimSpan{ActorID: id, From: at(from), To: at(to), Codex: id == one, Own: own}
	}
	lapsed := released(one, one, 9)
	lapsed.Lapsed = true
	for name, tc := range map[string]struct {
		log    []model.ClaimEvent
		starts []model.ClaimStart
		want   []model.ClaimSpan
	}{
		"nothing": {},
		"claimed twice with a break": {
			log:    []model.ClaimEvent{claimed(one, 1), released(one, one, 2), claimed(one, 5), released(one, one, 6)},
			starts: []model.ClaimStart{{ByID: one, At: at(1)}, {ByID: one, At: at(5)}},
			want:   []model.ClaimSpan{span(one, 1, 2, true), span(one, 5, 6, true)},
		},
		"two sessions one after the other": {
			log:  []model.ClaimEvent{claimed(one, 1), released(one, one, 2), claimed(other, 2), released(other, other, 6)},
			want: []model.ClaimSpan{span(one, 1, 2, true), span(other, 2, 6, true)},
		},
		"released by a person":           {log: []model.ClaimEvent{claimed(one, 1), released("alice", one, 9)}, want: []model.ClaimSpan{span(one, 1, 9, false)}},
		"released by its nameless token": {log: []model.ClaimEvent{claimed(one, 1), released("tok", one, 9)}, want: []model.ClaimSpan{span(one, 1, 9, true)}},
		"ran out, then released":         {log: []model.ClaimEvent{claimed(one, 1), lapsed}, want: []model.ClaimSpan{span(one, 1, 9, false)}},
		"still held":                     {log: []model.ClaimEvent{claimed(one, 1)}},
		"ran out, then another took it": {
			log: []model.ClaimEvent{claimed(one, 1), claimed(other, 5), released(other, other, 6)}, want: []model.ClaimSpan{span(other, 5, 6, true)},
		},
		"ran out, then claimed by the same": {
			log: []model.ClaimEvent{claimed(one, 1), claimed(one, 5), released(one, one, 6)}, want: []model.ClaimSpan{span(one, 5, 6, true)},
		},
		"a release of another id that starts alike": {log: []model.ClaimEvent{claimed(one, 1), released(two, two, 6)}},
		"a release that names no holder":            {log: []model.ClaimEvent{claimed(one, 1), released(one, "", 6)}},
		"cut at its limit": {
			log: []model.ClaimEvent{released(one, one, 1), claimed(one, 5), released(one, one, 6)}, want: []model.ClaimSpan{span(one, 5, 6, true)},
		},
		"a release stored after the next claim": {
			log:    []model.ClaimEvent{claimed(one, 1), claimed(one, 5), released(one, one, 2), released(one, one, 6)},
			starts: []model.ClaimStart{{ByID: one, At: at(1)}, {ByID: one, At: at(5)}},
			want:   []model.ClaimSpan{span(one, 1, 2, true), span(one, 5, 6, true)},
		},
		"a release and the next claim were never stored": {
			log:    []model.ClaimEvent{claimed(one, 1), released(one, one, 6)},
			starts: []model.ClaimStart{{ByID: one, At: at(1)}, {ByID: one, At: at(5)}},
		},
	} {
		t.Run(name, func(t *testing.T) {
			assert.Equal(t, tc.want, (&model.Task{ClaimLog: tc.log, ClaimStarts: tc.starts}).ClaimSpans())
		})
	}
}
