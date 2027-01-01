package mcpserver

import (
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
)

func TestReleaseOut_PassedOver(t *testing.T) {
	c := func(sha string) *releasemodel.Commit { return &releasemodel.Commit{SHA: sha, Title: "feat: " + sha} }
	st := &release.State{Answer: release.Answer{PassedOver: &release.PassedOver{
		Commit: c("cccc"), AcceptedAt: c("dddd"), Detail: "why",
		By: &release.Block{Reason: release.ReasonBack, Commit: c("bbbb"), Tasks: []string{"DEMO-1"}, Detail: "sent back"},
	}}}
	got, err := json.Marshal(releaseOut(st))
	require.NoError(t, err)
	assert.JSONEq(t, `{"commits_after_production":0,"earlier_may_ship":[],"passed_over":{
		"commit":{"sha":"cccc","title":"feat: cccc"},"detail":"why",
		"held_by":{"reason":"review_back","detail":"sent back","commit":{"sha":"bbbb","title":"feat: bbbb"},"tasks":["DEMO-1"]},
		"accepted_at":{"sha":"dddd","title":"feat: dddd"}}}`, string(got))

	got, err = json.Marshal(releaseOut(&release.State{}))
	require.NoError(t, err)
	assert.NotContains(t, string(got), "passed_over")
}
