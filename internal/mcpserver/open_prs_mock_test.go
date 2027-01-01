package mcpserver_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/release"
	releasemodel "iamhero.dev/internal/release/model"
	"iamhero.dev/pkg/errx"
)

// An orchestrator run puts a pull request on hold, sees why it waits, and ends the hold with
// the tool that ends one of a commit, as an agent: what a person set stays.
func TestMCP_HoldsAPullRequest(t *testing.T) {
	h, _ := runRig(t)
	releases, deliveries := mocks.NewReleases(t), mocks.NewDeliveries(t)
	h.cfg.Deliveries = deliveries
	h.serve(func(s *mcpserver.Server) { s.WithReleases(releases) })
	head := "cccccccccccccccccccccccccccccccccccccccc"
	at := time.Date(2026, 12, 24, 9, 0, 0, 0, time.UTC)
	pr := &deliverymodel.PR{Repo: "acme/app", Number: 7, State: deliverymodel.PROpen, HeadSHA: head}
	releases.EXPECT().OpenPulls(mock.Anything, h.project.ID).Return([]release.Pull{{TaskKey: "WORK-1", PR: pr, Waits: "no ok of a review"}}, nil).Once()
	out := askOf[mcpserver.OpenPRsOut](h.rig, "list_open_prs", map[string]any{"project_key": "WORK"})
	assert.Len(t, out.PRs, 1)
	assert.Equal(t, head, out.PRs[0].Head)
	assert.Equal(t, "none", out.PRs[0].Review)
	assert.Equal(t, "no ok of a review", out.PRs[0].Waits)

	for _, bad := range []map[string]any{{"reason": "x"}, {"reason": "x", "pr": 7, "sha": "a1b2c3d4"}} {
		bad["project_key"] = "WORK"
		assert.Contains(t, h.refused("hold_commit", bad), "either sha")
	}
	deliveries.EXPECT().HoldPR(mock.Anything, h.project.ID, "", 8, "x").Return(nil, delivery.ErrNoOpenPR).Once()
	h.refused("hold_commit", map[string]any{"project_key": "WORK", "pr": 8, "reason": "x"})
	pr.Holds = []deliverymodel.PRHold{{ID: bson.NewObjectID(), Reason: "count the rows", ByID: "tok-work", At: at}}
	deliveries.EXPECT().HoldPR(mock.Anything, h.project.ID, "", 7, "count the rows").Return(pr, nil).Once()
	held := askOf[mcpserver.ReleaseMarkOut](h.rig, "hold_commit", map[string]any{"project_key": "WORK", "pr": 7, "reason": "count the rows"})
	assert.Equal(t, 7, held.Mark.PR)
	assert.Equal(t, "tok-work", held.Mark.By)

	clear := map[string]any{"project_key": "WORK", "mark_id": held.Mark.ID}
	cleared := pr.Holds[0]
	cleared.ClearedAt, cleared.ClearedByID = &at, "tok-work"
	releases.EXPECT().ClearOfAgent(mock.Anything, h.project.ID, held.Mark.ID).Return(nil, release.ErrNoMark)
	deliveries.EXPECT().ClearPRHold(mock.Anything, h.project.ID, held.Mark.ID, true).Return(pr, &cleared, nil).Once()
	assert.Contains(t, h.must("clear_mark", clear), `"cleared_by":"tok-work"`)
	deliveries.EXPECT().ClearPRHold(mock.Anything, h.project.ID, held.Mark.ID, true).Return(nil, nil, delivery.ErrNoHold).Once()
	assert.Contains(t, h.refused("clear_mark", clear), release.ErrNoMark.Error())
	h.refused("list_open_prs", map[string]any{"project_key": "OTHER"})
}

// What GitHub said about a commit reaches the agent with the link to the log.
func TestMCP_ReleaseStatus(t *testing.T) {
	r := newRig(t)
	releases := mocks.NewReleases(t)
	r.serve(func(s *mcpserver.Server) { s.WithReleases(releases) })
	sha := "a1b2c3d400112233445566778899aabbccddeeff"
	releases.EXPECT().Status(mock.Anything, r.project.ID, "a1b2c3d4").Return(&release.CommitStatus{
		SHA: sha, Where: releasemodel.WhereWaiting,
		Steps: []releasemodel.Step{{Name: "tests", Failed: true, Conclusion: "timed_out", URL: "https://github.com/acme/app/runs/1"}},
	}, nil).Once()
	out := askOf[mcpserver.ReleaseStatusOut](r, "release_status", map[string]any{"project_key": "WORK", "sha": "a1b2c3d4"})
	assert.Equal(t, []string{sha, "waiting"}, []string{out.SHA, out.Where})
	assert.Len(t, out.Steps, 1)
	step := out.Steps[0]
	assert.False(t, step.OK)
	assert.Equal(t, []string{"tests", "timed_out", "https://github.com/acme/app/runs/1"}, []string{step.Name, step.Conclusion, step.LogURL})
	releases.EXPECT().Status(mock.Anything, r.project.ID, "ffffffff").Return(nil, errx.NotFound("iamhero did not see ffffffff")).Once()
	assert.Contains(t, r.refused("release_status", map[string]any{"project_key": "WORK", "sha": "ffffffff"}), "did not see")
}
