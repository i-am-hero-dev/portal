package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/orchestrator/model"
)

func TestLine_Heads(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	one := []model.Head{{SHA: a, Pull: "#7 of acme/app"}}
	for want, e := range map[string]model.Event{
		"DEMO-2 was handed over for review (now review), at the head " + a + " (pull request #7 of acme/app)":                                            {Kind: model.EventReview, Status: "review", Heads: one},
		"DEMO-2 is in review and nobody reviews it, at the head " + a + " (pull request #7 of acme/app) and " + b + " (pull request #8 of acme/other)":   {Kind: model.EventUnreviewed, Heads: append(one, model.Head{SHA: b, Pull: "#8 of acme/other"})},
		"session rev, which reviews, is free, and DEMO-2 waits for a review, at the head " + a:                                                           {Kind: model.EventReviewer, SessionID: "rev", Heads: []model.Head{{SHA: a, Pull: "<odd>"}}},
		"DEMO-2 got no review verdict in time, the review was of commit " + a:                                                                            {Kind: model.EventNoVerdict, SHA: a, Heads: one},
		"DEMO-2 got no review verdict in time, the review was of commit " + b + ", its open work is at the head " + a + " (pull request #7 of acme/app)": {Kind: model.EventNoVerdict, SHA: b, Heads: one},
		"DEMO-2 got no review verdict in time, at the head " + a + " (pull request #7 of acme/app)":                                                      {Kind: model.EventNoVerdict, SHA: "a1b2c3d4", Heads: one},
		"DEMO-2 was handed over for review": {Kind: model.EventReview},
		"DEMO-2 was handed over for review, but its decision in comment c1 comes first: it waits for an answer of Codex": {Kind: model.EventReview, Heads: one, Undecided: &model.Undecided{CommentID: "c1", Waits: "Codex"}},
	} {
		e.TaskKey = "DEMO-2"
		assert.Equal(t, want, line(&e))
	}
}
