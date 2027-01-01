package mcpserver

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/actor"
)

func TestReleaseOut_SaysWhetherAnApprovalCounts(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	l := &releasemodel.Line{Production: strings.Repeat("0", 40), Commits: []releasemodel.Commit{{SHA: a}, {SHA: b}}, Total: 2}
	marks := []releasemodel.Mark{
		{ID: bson.NewObjectID(), Kind: releasemodel.KindApproval, SHA: a, At: at, ByType: actor.TypeUser},
		{ID: bson.NewObjectID(), Kind: releasemodel.KindApproval, SHA: b, At: at, ByType: actor.TypeAgent},
		{ID: bson.NewObjectID(), Kind: releasemodel.KindHold, SHA: b, At: at},
		{ID: bson.NewObjectID(), Kind: releasemodel.KindApproval, SHA: b, At: at, ByType: actor.TypeUser},
	}
	back := &release.Verdict{TaskKey: "DEMO-1", SHA: b, At: at.Add(time.Hour)}
	out := releaseOut(&release.State{Line: l, Marks: marks, Standings: []release.Standing{
		{Commit: &l.Commits[0], Approval: &marks[0], Approvals: []release.Approval{{Mark: &marks[0], Back: back}}},
		{Commit: &l.Commits[1], Approval: &marks[1], Approvals: []release.Approval{{Mark: &marks[1], Back: back}, {Mark: &marks[3]}}},
	}})
	require.Len(t, out.Marks, 4)
	require.NotNil(t, out.Marks[0].Counts)
	assert.True(t, *out.Marks[0].Counts)
	assert.Equal(t, "Still counts, although a later review sent DEMO-1 back (bbbbbbbb, 2026-01-02 04:04 UTC). The approval of a person stays until it is withdrawn.", out.Marks[0].Note)
	require.NotNil(t, out.Marks[1].Counts)
	assert.False(t, *out.Marks[1].Counts)
	assert.Contains(t, out.Marks[1].Note, "That cancels the approval of an agent.")
	assert.Nil(t, out.Marks[2].Counts, "a hold is no approval")
	require.NotNil(t, out.Marks[3].Counts, "a second approval of the commit has its own answer")
	assert.True(t, *out.Marks[3].Counts)
	assert.Equal(t, "Counts until it is withdrawn: a person gave it.", out.Marks[3].Note)
}
