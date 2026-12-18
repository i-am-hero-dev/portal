//go:build integration

package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	tokenhandlers "iamhero.dev/internal/apitoken/handlers"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	"iamhero.dev/internal/project"
	projectmodel "iamhero.dev/internal/project/model"
	projectsvc "iamhero.dev/internal/project/service"
	projectstorage "iamhero.dev/internal/project/storage"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// realProjects lists the test project from the real storage.
type realProjects struct {
	stubProjects
	st *projectstorage.MongoStorage
}

func (r realProjects) List(ctx context.Context) ([]*projectmodel.Project, error) {
	return r.st.FindByTenant(ctx)
}

// TestGoalsPath_ProposeAcceptGetProject is the reproducible check of the path
// the goals chat ends in, on a throwaway project in its own tenant (no real
// project is touched): an agent session proposes the PRD (propose_prd), the
// project is unchanged until the owner accepts, the owner accepts in a web
// session, and get_project then returns the PRD with its origin.
//
// The interview itself is a model conversation and cannot run offline; what
// it produces is exactly one propose_prd call with the PRD text and a short
// note, which is what this test makes. The test keeps no chat text: the only
// free text that reaches the project is the PRD and the one-line note.
func TestGoalsPath_ProposeAcceptGetProject(t *testing.T) {
	c, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = c.Stop() })
	ses := mg.NewSessionBuilder(c.URI, "test_goals_path")
	require.NoError(t, ses.Connect(context.Background()))
	st := projectstorage.NewMongoStorage(ses, zap.NewNop())
	prdStore := projectstorage.NewPRDMongoStorage(ses)
	require.NoError(t, prdStore.EnsureIndexes(context.Background()))
	prdSvc, err := projectsvc.NewPRD(projectsvc.PRDConfig{Projects: st, PRD: prdStore, Logger: zap.NewNop()})
	require.NoError(t, err)

	base := tenant.Set(context.Background(), "tenant-goals-path")
	p := &projectmodel.Project{TenantID: "tenant-goals-path", Name: "Goals path check", Key: "GPATH"}
	require.NoError(t, st.Create(base, p))

	srv := &Server{cfg: Config{Projects: realProjects{st: st}, PRD: prdSvc, Logger: zap.NewNop(), BaseURL: "https://hub.example"}}
	// The goals chat runs as an agent session with a tasks:write token.
	agent := tokenhandlers.WithToken(actor.Set(base, actor.Actor{ID: "tok-goals", Type: actor.TypeAgent, Name: "goals interview"}),
		&tokenmodel.Token{Scopes: []string{tokenmodel.ScopeTasksWrite}})
	owner := project.WithOwnerSession(actor.Set(base, actor.Actor{ID: "owner-1", Type: actor.TypeUser, Name: "owner"}))

	// 1. Before anything: no PRD, no origin.
	_, out, err := srv.getProject(agent, nil, GetProjectIn{ProjectKey: "GPATH"})
	require.NoError(t, err)
	assert.Empty(t, out.Project.PRD)
	assert.Nil(t, out.Project.PRDOrigin)

	// 2. The interview ends in propose_prd: a draft, not the PRD.
	_, prop, err := srv.proposePRD(agent, nil, ProposePRDIn{ProjectKey: "GPATH", PRD: "## Why it exists\nchecks the goals path\n\n## Users\nthe owner", Note: "first version from the interview"})
	require.NoError(t, err)
	assert.Equal(t, "draft", prop.Status)
	assert.Equal(t, "https://hub.example/projects/"+p.ID.Hex()+"/goals", prop.GoalsURL)
	_, out, err = srv.getProject(agent, nil, GetProjectIn{ProjectKey: "GPATH"})
	require.NoError(t, err)
	assert.Empty(t, out.Project.PRD, "a proposal does not change the PRD in force")
	assert.Nil(t, out.Project.PRDOrigin)

	// 3. An agent cannot accept its own draft; only the owner's web session can.
	draft, err := prdSvc.ProposePRD(agent, p.ID.Hex(), "## Why it exists\nchecks the goals path\n\n## Users\nthe owner", "first version from the interview")
	require.NoError(t, err)
	_, err = prdSvc.AcceptPRDDraft(agent, p.ID.Hex(), draft.PRDDraft.Token())
	require.ErrorIs(t, err, project.ErrPRDOwnerOnly)
	var he *errx.Error
	require.ErrorAs(t, err, &he)

	// 4. The owner accepts: get_project returns the PRD and where it came from.
	_, err = prdSvc.AcceptPRDDraft(owner, p.ID.Hex(), draft.PRDDraft.Token())
	require.NoError(t, err)
	_, out, err = srv.getProject(agent, nil, GetProjectIn{ProjectKey: "GPATH"})
	require.NoError(t, err)
	assert.Equal(t, "## Why it exists\nchecks the goals path\n\n## Users\nthe owner", out.Project.PRD)
	assert.NotEmpty(t, out.Project.PRDUpdatedAt)
	require.NotNil(t, out.Project.PRDOrigin)
	assert.Equal(t, "user", out.Project.PRDOrigin.SavedByType, "the owner accepted it")
	assert.Equal(t, "owner", out.Project.PRDOrigin.SavedBy)
	assert.Equal(t, "accepted draft from goals interview: first version from the interview", out.Project.PRDOrigin.Reason)
	assert.NotEmpty(t, out.Project.PRDOrigin.SavedAt)

	// 5. The history holds exactly one version, with that reason and no chat.
	vs, err := prdSvc.PRDVersions(owner, p.ID.Hex())
	require.NoError(t, err)
	require.Len(t, vs, 1)
	assert.Equal(t, out.Project.PRDOrigin.Reason, vs[0].Reason)
}
