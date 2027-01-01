package handlers_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
)

// The task shows what the merge gate found for the present head, check by check.
func TestTask_MergeGate(t *testing.T) {
	r, path := newTaskRig()
	head := strings.Repeat("c", 40)
	pr := deliverymodel.PR{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: head}
	r.rec = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{pr}}
	_, html := r.do(t, "GET", path, nil)
	assert.NotContains(t, html, "merge-gate", "no look yet, no list")

	r.rec.PRs[0].Gate = &deliverymodel.MergeGate{SHA: head, Checks: []deliverymodel.GateCheck{
		{Name: deliverymodel.GatePull, State: deliverymodel.GatePassed},
		{Name: deliverymodel.GateCI, State: deliverymodel.GateHolds, Reason: "check " + evil, URL: "https://github.com/acme/app/runs/2"},
		{Name: deliverymodel.GateTier, State: deliverymodel.GateUnseen},
		{Name: deliverymodel.GateReviews, State: deliverymodel.GatePassed, Reason: "a review said ok to ccccccc"},
		{Name: deliverymodel.GateTierReviews, State: deliverymodel.GateWaits, Reason: "the security review is not done yet"},
		{Name: deliverymodel.GateScenarios, State: deliverymodel.GateHolds, Reason: "S1 failed; after the merge: S2"},
	}}
	_, html = r.do(t, "GET", path, nil)
	for _, want := range []string{"PASSED", "BLOCKS", "NOT YET", "WAITS", `href="https://github.com/acme/app/runs/2"`, `href="#task-tabs"`, `href="#task-scenarios"`, "S1 failed; after the merge: S2", "reviews of the tier", "a review said ok to ccccccc", "the security review is not done yet", "&lt;img"} {
		assert.Contains(t, html, want)
	}
	assert.NotContains(t, html, "<img")

	assert.NotContains(t, html, "the hold")

	r.rec.PRs[0].AddHold(&deliverymodel.PRHold{ID: bson.NewObjectID(), Reason: "count the rows"})
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "the hold", "a hold stops a merge that every condition allows")

	r.rec.PRs[0].HeadSHA = strings.Repeat("d", 40)
	_, html = r.do(t, "GET", path, nil)
	assert.NotContains(t, html, "S1 failed", "of an earlier head")
}

// What comes after the merge has its own list, and a condition with a link leads to GitHub.
func TestTask_MergeGateShowsWhatWasStored(t *testing.T) {
	r, path := newTaskRig()
	head := strings.Repeat("c", 40)
	pr := deliverymodel.PR{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, Branch: "hero/DEMO-1", HeadSHA: head}
	pr.Gate = &deliverymodel.MergeGate{SHA: head, Checks: []deliverymodel.GateCheck{
		{Name: deliverymodel.GateCI, State: deliverymodel.GateWaits, Reason: "still running or waiting for a machine: build", URL: "https://github.com/acme/app/pull/7/checks"},
		{Name: deliverymodel.GateReviews, State: deliverymodel.GateUnseen},
		{Name: deliverymodel.GateScenarios, State: deliverymodel.GateUnseen, Later: []string{"S5", "S6"}},
	}}
	r.rec = &deliverymodel.Delivery{TaskKey: "DEMO-1", PRs: []deliverymodel.PR{pr}}
	_, html := r.do(t, "GET", path, nil)
	assert.Contains(t, html, `href="https://github.com/acme/app/pull/7/checks"`)
	assert.Contains(t, html, ">to check after the merge: S5, S6<")

	r.rec.PRs[0].Gate.Checks[2].Reason = "failed: S1"
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "failed: S1; to check after the merge: S5, S6")
}
