package views

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
)

// An ended hosted session is offered only while its machine keeps it, also
// when the task has a repository it never worked in.
func TestTakeOverable_HostedSession(t *testing.T) {
	m := bson.NewObjectID()
	r := &model.Run{Mode: model.ModeAuto, Pipeline: model.SessionPipeline, KeeperSession: true, State: model.RunCleaned, SessionID: "s", Repos: []string{"acme/shop"}, RunnerID: &m}
	d := &RunsData{Runs: []*model.Run{r}, Machines: []Machine{{ID: m.Hex(), Name: "studio"}}}
	require.Nil(t, d.TakeOverable())
	r.Hosted.Kept = true
	require.Same(t, r, d.TakeOverable())

	r.State, r.Pipeline = model.RunRunning, model.CodexPipeline
	r.Repos = nil
	require.False(t, liveTakeOverable(r), "Codex keeps no conversation for the owner")
}
