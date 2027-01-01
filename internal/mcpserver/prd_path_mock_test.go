package mcpserver_test

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
)

// The goals chat ends in propose_prd, which makes a draft and names the page where
// the owner accepts it; get_project then returns the PRD with where it came from,
// and no origin while there is none.
func TestGoalsPath_ProposeAcceptGetProject(t *testing.T) {
	r := newRig(t)
	prd := projectmocks.NewPRDService(t)
	r.cfg.PRD = prd
	const text, note = "## Why it exists\nchecks the goals path", "first version from the interview"
	prd.EXPECT().ProposePRD(mock.Anything, r.project.ID.Hex(), text, note).Return(r.project, nil).Once()
	prd.EXPECT().LatestPRDVersion(mock.Anything, r.project.ID.Hex()).Return(&projectmodel.PRDVersion{
		AuthorType: "user", AuthorName: "alice", Reason: "accepted draft from goals interview: " + note, ChangedAt: timeAt("2026-12-01T10:00:00Z"),
	}, nil).Once()
	r.serve()
	get := func() mcpserver.ProjectOut {
		var out mcpserver.ProjectOut
		require.NoError(t, json.Unmarshal([]byte(r.must("get_project", map[string]any{"project_key": "WORK"})), &out))
		return out
	}

	assert.Nil(t, get().Project.PRDOrigin)
	got := r.must("propose_prd", map[string]any{"project_key": "WORK", "prd": text, "note": note})
	assert.Contains(t, got, `"status":"draft"`)
	assert.Contains(t, got, `"goals_url":"http://hub.test/projects/`+r.project.ID.Hex()+`/goals"`)
	assert.Empty(t, get().Project.PRD, "a proposal does not change the PRD in force")

	r.project.PRD, r.project.PRDUpdatedAt = text, new(timeAt("2026-12-01T10:00:00Z"))
	out := get().Project
	assert.Equal(t, text, out.PRD)
	assert.NotEmpty(t, out.PRDUpdatedAt)
	assert.Equal(t, &mcpserver.PRDOriginOut{SavedAt: "2026-12-01T10:00:00Z", SavedByType: "user", SavedBy: "alice", Reason: "accepted draft from goals interview: " + note}, out.PRDOrigin)
}
