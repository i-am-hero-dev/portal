package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/apitoken"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/handlers/mocks"
	pullmocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/pkg/actor"
)

// Only a key of the role Project manager has a build of a reviewed head asked for.
func TestMCP_RebuildPR(t *testing.T) {
	r := newRig(t)
	pulls, records := pullmocks.NewTaskPulls(t), releasemocks.NewRecords(t)
	r.serve(func(s *mcpserver.Server) { s.WithRebuild(pulls, records) })
	args := map[string]any{"task_key": "WORK-1", "sha": "a1"}

	run := roleKey(apitokenmodel.KeyProjectManager)
	run.RunID = "r1"
	noRole := roleKey(apitokenmodel.KeyProjectManager)
	noRole.Role = ""
	assistant := roleKey(apitokenmodel.KeyProjectManager)
	assistant.Purpose = apitoken.PurposeAssistant
	for name, key := range map[string]*apitokenmodel.Token{
		"a run": run, "no role": noRole, "the assistant": assistant, "an executor": roleKey(apitokenmodel.KeyExecutor),
		"the dispatcher": roleKey(apitokenmodel.KeyDispatcher), "the technical lead": roleKey(apitokenmodel.KeyTechnicalLead),
	} {
		r.as = asToken(key)
		assert.NotEmpty(t, r.refused("rebuild_pr", args), name)
	}
	r.as = nil // a browser session: the owner has the button
	assert.Contains(t, r.refused("rebuild_pr", args), "Project manager")

	r.as = limitedToWork
	assert.NotEmpty(t, r.refused("rebuild_pr", args), "an area limit")

	// A key that calls itself "user" is still named: the owner did not ask.
	r.caller.Type = actor.TypeUser
	manager := roleKey(apitokenmodel.KeyProjectManager)
	r.as = asToken(manager)
	open := []release.Pull{{PR: &deliverymodel.PR{Repo: "acme/app", Number: 7, HeadSHA: "a1", Branch: "hero/WORK-1"}, Reviewed: release.ReviewOK}}
	records.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{}, nil)
	pulls.EXPECT().PullsOf(mock.Anything, mock.Anything).Return(open, nil)
	records.EXPECT().AskBuild(mock.MatchedBy(func(ctx context.Context) bool {
		who := actor.FromContext(ctx, "")
		return who.Type == actor.TypeAgent && who.Name == manager.Name+" · key "+manager.KeyID()
	}), r.work.ProjectID, "acme/app", 7, "a1").Return(nil).Once()
	assert.Contains(t, r.must("rebuild_pr", args), `"number":7`)

	assert.Contains(t, r.refused("rebuild_pr", map[string]any{"task_key": "WORK-1", "sha": "a0"}), "has this head")
	open[0].Reviewed = ""
	assert.Contains(t, r.refused("rebuild_pr", args), "no ok of a review")

	open[0].Reviewed, open[0].Branch = release.ReviewOK, "hero/WORK-2"
	assert.Contains(t, r.refused("rebuild_pr", args), "from the branch of WORK-1", "a shared pull request")
	open[0].Branch = "hero/WORK-1"

	two := releasemocks.NewRecords(t)
	twins := pullmocks.NewTaskPulls(t)
	r.serve(func(s *mcpserver.Server) { s.WithRebuild(twins, two) })
	two.EXPECT().Get(mock.Anything, r.work.ID).Return(&deliverymodel.Delivery{}, nil)
	twins.EXPECT().PullsOf(mock.Anything, mock.Anything).Return([]release.Pull{open[0], open[0]}, nil)
	assert.Contains(t, r.refused("rebuild_pr", args), "more than one")
}
