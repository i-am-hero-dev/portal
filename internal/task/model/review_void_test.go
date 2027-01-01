package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Each way an ok comes to count for nothing has its own words.
func TestReview_WhyVoid(t *testing.T) {
	over := &Review{Verdict: ReviewOK}
	over.SetOver()
	foreign := &Review{Verdict: ReviewOK}
	foreign.SetAside()
	for name, c := range map[string]struct {
		r    *Review
		want string
	}{
		"counts":             {&Review{Verdict: ReviewOK}, ""},
		"a back":             {&Review{Verdict: ReviewBack, ReviewerUnknown: true}, ""},
		"unknown":            {&Review{Verdict: ReviewOK, ReviewerUnknown: true}, "reviewer not known"},
		"its review is over": {over, "its review was over"},
		"another back stays": {&Review{Verdict: ReviewOK, Late: true, Foreign: true, BackStays: true}, "another reviewer's back stands"},
		"foreign":            {foreign, "its commit is not the work under review"},
		"release only":       {&Review{Verdict: ReviewOK, Late: true, Foreign: true, About: "a1b2c3d4"}, ""},
		"beside":             {&Review{Verdict: ReviewOK, Late: true}, "it stands beside another verdict"},
	} {
		assert.Equal(t, c.want, c.r.WhyVoid(), name)
	}
	release := &Review{Verdict: ReviewOK, Summary: "good", Late: true, Foreign: true, About: "a1b2c3d4"}
	assert.Contains(t, release.Markdown(), "(counts only for the release of its commit)")
}
