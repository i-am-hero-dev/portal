package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Every should says how it is reached, and from the second review only a blocker sends back.
func TestReviewCheckShoulds(t *testing.T) {
	should := func(change func(p *ReviewPoint)) ReviewPoint {
		p := ReviewPoint{Severity: SeverityShould, What: "the list is empty", Reached: "a user opens it"}
		if change != nil {
			change(&p)
		}
		return p
	}
	silent := func(p *ReviewPoint) { p.Reached = " " }
	nit := ReviewPoint{Severity: SeverityNit, What: "a typo"}
	const reached, later = "says in reached", "only a blocker sends it back"
	for name, c := range map[string]struct {
		round     int
		verdict   string
		points    []ReviewPoint
		followUps []ReviewPoint
		want      string
	}{
		"first back":     {1, ReviewBack, []ReviewPoint{should(nil)}, nil, ""},
		"no reached":     {1, ReviewBack, []ReviewPoint{should(silent)}, nil, reached},
		"with a harm":    {1, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { silent(p); p.Harm = HarmDataLoss })}, nil, reached},
		"a regression":   {1, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { silent(p); p.What = "Regression: gone" })}, nil, reached},
		"a new case":     {1, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { silent(p); p.NewCase = true })}, nil, reached},
		"a follow-up":    {1, ReviewOK, nil, []ReviewPoint{should(silent)}, reached},
		"later":          {2, ReviewBack, []ReviewPoint{should(nil)}, nil, later},
		"later harm":     {2, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { p.Harm = HarmDataLoss })}, nil, later},
		"later gone":     {2, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { p.What = " Regression: gone" })}, nil, later},
		"later new case": {2, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { p.NewCase = true })}, nil, later},
		"later blank":    {2, ReviewBack, []ReviewPoint{should(func(p *ReviewPoint) { p.Harm = "  " })}, nil, later},
		"later harm nit": {2, ReviewBack, []ReviewPoint{{Severity: SeverityNit, What: "lost", Harm: HarmDataLoss}}, nil, later},
		"later blocker":  {2, ReviewBack, []ReviewPoint{{Severity: " blocker ", What: "lost"}, should(nil)}, nil, ""},
		"later nits":     {2, ReviewBack, []ReviewPoint{nit}, nil, ""}, // Normalize refuses them
		"later ok":       {2, ReviewOK, nil, []ReviewPoint{should(nil)}, ""},
	} {
		r := &Review{Verdict: c.verdict, Round: c.round, Points: c.points, FollowUps: c.followUps}
		err := r.CheckShoulds()
		if c.want == "" {
			assert.NoError(t, err, name)
			continue
		}
		assert.ErrorContains(t, err, c.want, name)
	}
}
