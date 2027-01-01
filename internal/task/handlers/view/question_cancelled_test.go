package view

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	"iamhero.dev/pkg/actor"
)

// An agent approved a, and a later review cancelled that: a is not approved for release.
func TestAnswer_ACancelledApprovalIsNone(t *testing.T) {
	for reason, said := range map[release.Reason]string{
		release.ReasonNoReview: "Approved for release: aaaaaaaa, bbbbbbbb, cccccccc.",
		release.ReasonBack:     "Approved for release: bbbbbbbb, cccccccc. Not approved, sent back or on hold: aaaaaaaa.",
		"":                     "Approved for release: bbbbbbbb, cccccccc. No approval needed, nothing holds them: aaaaaaaa.",
	} {
		d, shown := newCommitDesk(), "bc"
		a := &d.st.Standings[0]
		a.Approval.ByType, a.Approvals = actor.TypeAgent, []release.Approval{{Mark: a.Approval, Back: &release.Verdict{TaskKey: "DEMO-1"}}}
		if a.Block.Reason = reason; reason == "" {
			a.Block = nil
		}
		if reason == release.ReasonNoReview {
			shown = "abc"
		}
		require.Equal(t, 200, d.post(t, "Q1", yes(shown)), reason)
		assert.Len(t, d.approved, len(shown))
		assert.Contains(t, d.said, said)
	}
}
