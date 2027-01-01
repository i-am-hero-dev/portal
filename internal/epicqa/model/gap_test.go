package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestWithDecisions(t *testing.T) {
	const key = "DEMO-1/gap/S1/sort-order"
	at := time.Date(2026, 12, 30, 12, 0, 0, 0, time.UTC)
	q := func(id, gap, with, replaces string) taskmodel.Question {
		out := taskmodel.Question{ID: id, Gap: gap, Text: "Which order?", Replaces: replaces}
		if with != "" {
			out.Answer, out.AnsweredWith, out.AnsweredAt = "By name.", with, &at
		}
		return out
	}
	own := taskmodel.AnswerOwn
	for name, c := range map[string]struct {
		asked []taskmodel.Question
		want  string
	}{
		"nobody asked":            {nil, ""},
		"no answer yet":           {[]taskmodel.Question{q("Q1", key, "", "")}, ""},
		"the owner's words":       {[]taskmodel.Question{q("Q1", key, own, "")}, "Q1"},
		"the recommended one":     {[]taskmodel.Question{q("Q1", key, taskmodel.AnswerRecommended, "")}, "Q1"},
		"two models agreed":       {[]taskmodel.Question{q("Q1", key, taskmodel.AnswerAgreed, "")}, ""},
		"moot":                    {[]taskmodel.Question{q("Q1", key, taskmodel.AnswerMoot, "")}, ""},
		"moot, then asked again":  {[]taskmodel.Question{q("Q1", key, taskmodel.AnswerMoot, ""), q("Q2", key, own, "")}, "Q2"},
		"replaced by a newer one": {[]taskmodel.Question{q("Q1", key, own, ""), q("Q2", "", own, "Q1")}, "Q2"},
		"about something else":    {[]taskmodel.Question{q("Q1", "", own, "")}, ""},
		"about a longer key":      {[]taskmodel.Question{q("Q1", key+"-desc", own, "")}, ""},
		"about a shorter key":     {[]taskmodel.Question{q("Q1", key[:len(key)-1], own, "")}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			got := WithDecisions([]Finding{{Key: key, Kind: KindGap}, {Key: key, Kind: KindDefect}}, &taskmodel.Task{Questions: c.asked})
			assert.Equal(t, c.want, got[0].Decided)
			assert.Empty(t, got[1].Decided, "a defect waits for no decision")
		})
	}
}
