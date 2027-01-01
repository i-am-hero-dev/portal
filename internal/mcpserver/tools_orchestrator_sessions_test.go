package mcpserver

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// Like the settings page: a day after a session is gone it is not listed, its choice stays.
func TestOrchestratorSettings_AGoneSessionLeavesTheList(t *testing.T) {
	set := &model.Settings{Sessions: []string{"live", "old"}, Reviewers: []string{"pm"}}
	var out OrchestratorOut
	ListedSessions(&out, set, []orchestrator.Session{
		{ID: "live"},
		{ID: "old", GoneSince: utc.Now().Add(-25 * time.Hour)},
		{ID: "pm", NoWork: true, NoReview: true, KeyRole: "Project manager"},
	})

	require.Len(t, out.Sessions, 2)
	assert.Equal(t, "live", out.Sessions[0].SessionID)
	assert.Equal(t, useNone, out.Sessions[1].Use, "its key allows no use")
	assert.Equal(t, []string{"live", "old"}, set.Sessions)
}
