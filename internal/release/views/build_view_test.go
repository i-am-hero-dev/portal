package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/release"
)

func TestBuildOffer(t *testing.T) {
	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	red := func(builds ...deliverymodel.HandBuild) *release.Pull {
		return &release.Pull{TaskKey: "DEMO-1", Reviewed: release.ReviewOK, Builds: builds, PR: &deliverymodel.PR{
			Branch: "hero/DEMO-1", HeadSHA: "a1", Gate: &deliverymodel.MergeGate{SHA: "a1", Build: "build"},
			Checks: []deliverymodel.PRCheck{{Name: "build", Conclusion: "failure", At: now.Add(-time.Hour)}},
		}}
	}
	taken := func(state, result string) deliverymodel.HandBuild {
		return deliverymodel.HandBuild{State: state, Result: result, StartedAt: now.Add(-time.Minute), EndedAt: now}
	}
	noOK := red()
	noOK.Reviewed = ""
	namesake := red(taken(deliverymodel.BuildRunning, ""))
	namesake.PR.Checks[0].At = now
	refused := red(deliverymodel.HandBuild{State: deliverymodel.BuildRefused, Why: "a build is queued or running"})
	lostOK := red(refused.Builds...)
	lostOK.Reviewed = ""
	green := red(refused.Builds...)
	green.PR.Checks[0].Conclusion = "success"
	for name, tc := range map[string]struct {
		p      *release.Pull
		note   string
		button bool
	}{
		"ready":       {red(), "", true},
		"no ok":       {noOK, "", false},
		"asked":       {red(deliverymodel.HandBuild{State: deliverymodel.BuildAsked, At: now}), "has not started it yet", false},
		"taken":       {red(taken(deliverymodel.BuildReserved, "")), "no run on GitHub yet", false},
		"requested":   {red(taken(deliverymodel.BuildRequested, "")), "no run on GitHub yet", false},
		"namesake":    {namesake, "is running", false},
		"ended green": {red(taken(deliverymodel.BuildEnded, "success")), "ended green", false},
		"ended red":   {red(taken(deliverymodel.BuildEnded, "failure")), "ended red", true},
		"used": {red(taken(deliverymodel.BuildEnded, "failure"), taken(deliverymodel.BuildEnded, "failure")),
			"extra builds of this commit are used", false},
		"green, red again": {red(deliverymodel.HandBuild{State: deliverymodel.BuildEnded, Result: "success", EndedAt: now.Add(-2 * time.Hour)}),
			"later one ended red", true},
		"no end after 2h":       {red(deliverymodel.HandBuild{State: deliverymodel.BuildRunning, StartedAt: now.Add(-3 * time.Hour)}), "after 2 hours", true},
		"refused":               {refused, "Not started: a build is", true},
		"refused, ok withdrawn": {lostOK, "Not started: a build is", false},
		"refused, green now":    {green, "Not started: a build is", false},
	} {
		note, button := buildOffer(tc.p, now)
		assert.Contains(t, note, tc.note, name)
		assert.Equal(t, tc.button, button, name)
	}
}
