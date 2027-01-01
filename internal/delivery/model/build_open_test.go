package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestPR_BuildOpen(t *testing.T) {
	gate := func(build string, built bool) *MergeGate {
		return &MergeGate{SHA: "a", Build: build, BuildKnown: true, Built: built}
	}
	unread := &MergeGate{SHA: "a"} // the rules could not be read, or a record from before
	later := func(build string) *MergeGate {
		g := gate(build, false)
		g.At = time.Unix(100, 0)
		return g
	}
	for name, c := range map[string]struct {
		pr            PR
		open, unknown bool
	}{
		"not built":                        {PR{Gate: gate("build", false)}, true, false},
		"red":                              {PR{CI: &CIResult{Check: "build"}}, true, false},
		"a green result that no look saw":  {PR{Gate: gate("build", false), CI: &CIResult{Check: "build", Passed: true}}, true, false},
		"red after a green look":           {PR{Gate: gate("build", true), CI: &CIResult{Check: "build", EndedAt: time.Unix(200, 0)}}, true, false},
		"red of another check":             {PR{Gate: gate("build", true), CI: &CIResult{Check: "other", EndedAt: time.Unix(200, 0)}}, false, false},
		"back on a built head":             {PR{Gate: gate("build", true)}, false, false},
		"a push before any look at it":     {PR{Build: "build", Gate: &MergeGate{SHA: "b", Built: true}}, true, false},
		"a repo without a build":           {PR{Gate: gate("", false), Build: "build"}, false, false},
		"into another branch":              {PR{Base: "release", Gate: gate("build", false)}, false, false},
		"a check the rules no longer name": {PR{CI: &CIResult{Check: "old", Passed: true}, Gate: later("new")}, true, false},
		"the build was taken out":          {PR{CI: &CIResult{Check: "old"}, Gate: later("")}, false, false},
		"a result after that look":         {PR{CI: &CIResult{Check: "new", Passed: true, EndedAt: time.Unix(200, 0)}, Gate: later("old")}, true, false},
		"never looked at":                  {PR{}, false, true},
		"rules not read":                   {PR{Gate: unread}, false, true},
		"rules not read, name known":       {PR{Gate: unread, Build: "build"}, true, false},
	} {
		c.pr.HeadSHA = "a"
		_, open := c.pr.BuildOpen()
		assert.Equal(t, c.open, open, name)
		assert.Equal(t, c.unknown, c.pr.BuildUnknown(), name)
	}
}

func TestPR_FollowKeepsTheNameOfTheBuild(t *testing.T) {
	was := &PR{HeadSHA: "a", Build: "build"}
	p := &PR{HeadSHA: "b"}
	p.follow(was)
	assert.Equal(t, "build", p.Build)
}

// Rules that cannot be read say nothing: the name of the build stays.
func TestPR_SetGateKeepsTheNameWhenRulesAreUnread(t *testing.T) {
	d := &Delivery{PRs: []PR{{Repo: "acme/app", Number: 1, State: PROpen, HeadSHA: "a", Build: "build"}}}
	kept, _ := d.SetGate("acme/app", 1, &MergeGate{SHA: "a"})
	assert.True(t, kept)
	assert.Equal(t, "build", d.PRs[0].Build)

	d.SetGate("acme/app", 1, &MergeGate{SHA: "a", BuildKnown: true})
	assert.Empty(t, d.PRs[0].Build, "read, and there is none")
}
