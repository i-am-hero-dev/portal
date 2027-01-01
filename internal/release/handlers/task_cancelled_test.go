package handlers_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/actor"
)

// An agent approved the commit, a review sent it back, and an ok lets it ship.
func TestTaskRow_ACancelledApproval(t *testing.T) {
	r, path := newTaskRig()
	s := &r.st.Standings[0]
	s.Approval.ByType, s.Approval.At = actor.TypeAgent, time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.Approvals = []release.Approval{{Mark: s.Approval}}
	_, html := r.do(t, "GET", path, nil)
	assert.Contains(t, html, "APPROVED<")
	assert.Contains(t, html, "It then needs a review again.")

	s.Approvals[0].Back, s.Approvals[0].Accepted = &release.Verdict{TaskKey: "DEMO-1", At: s.Approval.At.Add(time.Hour)}, true
	_, html = r.do(t, "GET", path, nil)
	assert.Contains(t, html, "MAY SHIP")
	assert.Contains(t, html, "APPROVAL LAPSED<")
	assert.NotContains(t, html, "APPROVED<")
	assert.Contains(t, html, "A later review cancelled it for this commit. It may ship on the later ok.")
	assert.NotContains(t, html, "needs a review again")
}
