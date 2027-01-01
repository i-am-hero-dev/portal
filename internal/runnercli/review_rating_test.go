package runnercli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
)

// Every finding is rated in words the hub knows; lost data and a regression are no nits.
func TestParseReview_Ratings(t *testing.T) {
	for _, tc := range []struct{ severity, likelihood, harm, text, want string }{
		{"should-fix", " Now ", "", "bug", "should-fix now "},
		{"nit", "theoretical", "", "name", "nit theoretical "},
		{"nit", "theoretical", "Data-Loss", "it is lost", "should-fix theoretical data_loss"},
		{"nit", "sometimes", "none", "Regression: gone", "should-fix sometimes "},
		{"should-fix", "", "left out", "bug", "should-fix now "},
		{"nit", "often", "-", "name", "nit now "},
		{"should-fix", "theoretical", "outage", "bug", "should-fix theoretical "},
		{"nit", "theoretical", "DataLoss", "bug", "should-fix theoretical data_loss"},
		{"nit", "sometimes", "security hole", "bug", "should-fix sometimes security"},
	} {
		res, err := parseReview(fmt.Appendf(nil, `{"summary":"s","findings":[{"severity":%q,"likelihood":%q,"harm":%q,"text":%q}]}`, tc.severity, tc.likelihood, tc.harm, tc.text))
		require.NoError(t, err, tc)
		f := append(res.Back, res.Nits...)[0]
		assert.Equal(t, tc.want, f.Severity+" "+f.Likelihood+" "+f.Harm)
	}
}

// A bad rating costs neither the other findings nor the verdict.
func TestCheckVerdict_ABadRatingLosesNothing(t *testing.T) {
	res, err := parseReview([]byte(`{"summary":"s","findings":[
		{"severity":"should-fix","likelihood":"often","text":"one"},
		{"severity":"should-fix","text":"two"},
		{"severity":"should-fix","likelihood":"sometimes","harm":"outage","text":"three"}]}`))
	require.NoError(t, err)
	rv := checkVerdict(res, "")
	assert.Equal(t, "back", rv.Verdict)
	require.Len(t, rv.Points, 3)
	for i, want := range []string{"one now ", "two now ", "three sometimes "} {
		assert.Equal(t, want, rv.Points[i].What+" "+rv.Points[i].Likelihood+" "+rv.Points[i].Harm)
	}
}

// A harm that nobody knows does not make a rare finding weigh more on the hub.
func TestCheckVerdict_ARareFindingWithABadHarmSendsNothingBack(t *testing.T) {
	res, err := parseReview([]byte(`{"summary":"s","findings":[
		{"severity":"should-fix","likelihood":"sometimes","harm":"outage","text":"one"},
		{"severity":"blocking","likelihood":"theoretical","harm":"outage","text":"two"}]}`))
	require.NoError(t, err)
	rv := checkVerdict(res, "")
	got := &taskmodel.Review{Verdict: rv.Verdict, Summary: rv.Summary, Round: 1}
	for _, p := range rv.Points {
		got.Points = append(got.Points, taskmodel.ReviewPoint{Severity: p.Severity, Where: p.Where, What: p.What, Likelihood: p.Likelihood, Harm: p.Harm})
	}
	require.NoError(t, got.RequireLikelihood())
	require.NoError(t, got.Normalize())
	assert.Equal(t, taskmodel.ReviewOK, got.Verdict)
	assert.Len(t, got.FollowUps, 2)
}

// What is cut off is what the hub would only file: twenty rare blockers do not hide the
// one finding that sends the task back.
func TestCheckVerdict_WhatIsLikelyNowIsNotCutOff(t *testing.T) {
	res := ReviewResult{Summary: "s"}
	for range maxPoints {
		res.Back = append(res.Back, ReviewFinding{Severity: sevBlocking, Likelihood: "theoretical", Text: "rare"})
	}
	res.Back = append(res.Back, ReviewFinding{Severity: sevShouldFix, Likelihood: "now", Text: "it breaks"})
	rv := checkVerdict(res, "")
	require.Len(t, rv.Points, maxPoints)
	assert.Equal(t, "it breaks", rv.Points[0].What)
}

// Every checker has the rule, and the round of the task when the hub sent it. The attempt
// inside a run is never called a round, and changes no round.
func TestCheckerPrompts_NameTheRound(t *testing.T) {
	const hard = `So only a blocker sends it back now`
	for round := range 5 {
		r := &proto.Run{TaskKey: "DEMO-1", Title: "x", ReviewRound: round, Review: &proto.ReviewJob{Kind: tasktier.ReviewCheck, SHA: strings.Repeat("a", 40)}}
		security := *r
		security.Review = &proto.ReviewJob{Kind: tasktier.ReviewSecurity, SHA: r.Review.SHA}
		check := proto.Run{TaskKey: "DEMO-1", Title: "x", ReviewRound: round, Pipeline: checkPipeline}
		for name, p := range map[string]string{
			"check":                  commitPrompt(r, &commitSource{}),
			"security":               commitPrompt(&security, &commitSource{}),
			"check@v1":               reviewPrompt(&check, "/w", "/w/diff", "/w/findings.json", 1),
			"review@v1, 2nd attempt": reviewPrompt(r, "/w", "/w/diff", "/w/findings.json", 2),
		} {
			assert.Contains(t, p, shouldIs, name)
			assert.NotContains(t, p, "%!", name)
			assert.NotContains(t, p, "review round 0", name)
			if round == 0 {
				assert.NotContains(t, p, "This is review round", name)
			} else {
				assert.Contains(t, p, fmt.Sprintf("This is review round %d of the task.", round), name)
			}
			assert.Equal(t, round >= 2, strings.Contains(p, hard), "%s, round %d", name, round)
		}
		assert.Contains(t, reviewPrompt(&check, "/w", "/w/diff", "/w/findings.json", 1), "(attempt 1 of at most 1 of this run)")
		assert.Contains(t, reviewPrompt(r, "/w", "/w/diff", "/w/findings.json", 1), "(attempt 1 of at most 2 of this run)")
	}
}
