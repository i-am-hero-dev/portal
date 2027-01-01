//go:build integration

package tierrefresh_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"

	eventmocks "iamhero.dev/internal/agentevent/mocks"
	installmocks "iamhero.dev/internal/ghinstall/mocks"
	runnermocks "iamhero.dev/internal/runner/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	agentmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/ghinstall"
	projectmodel "iamhero.dev/internal/project/model"
	runnermodel "iamhero.dev/internal/runner/model"
	runnersvc "iamhero.dev/internal/runner/service"
	"iamhero.dev/internal/tasktier"
	tierwire "iamhero.dev/internal/tasktier/wire"
	"iamhero.dev/internal/tierrefresh"
	"iamhero.dev/pkg/tenant"
)

// demo resolves alice's one project for the services that change its repo.
func demo(t *testing.T, p *projectmodel.Project) *eventmocks.ProjectResolver {
	m := eventmocks.NewProjectResolver(t)
	m.EXPECT().GetByID(mock.Anything, mock.Anything).Return(p, nil).Maybe()
	return m
}

// routeService is the real route service over the stored routes.
func (s *site) routeService(p *projectmodel.Project) *eventsvc.RouteService {
	sessions := eventmocks.NewProjectSessionStorage(s.t)
	sessions.EXPECT().ProjectSessions(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(nil, nil).Maybe()
	routes, err := eventsvc.NewRouteService(eventsvc.RouteConfig{
		Storage: s.projects.routeStorage(s.t), Sessions: sessions, Projects: demo(s.t, p),
		Tasks: eventmocks.NewTaskResolver(s.t), Logger: zap.NewNop(),
	})
	require.NoError(s.t, err)
	return routes
}

// runDefaults is the real run defaults service over the stored rows.
func (s *site) runDefaults(p *projectmodel.Project, routes *eventsvc.RouteService) *runnersvc.RunDefaults {
	projects := runnermocks.NewProjects(s.t)
	projects.EXPECT().List(mock.Anything).Return([]*projectmodel.Project{p}, nil).Maybe()
	runners := runnermocks.NewOwnRunners(s.t)
	runners.EXPECT().List(mock.Anything).Return(nil, nil).Maybe()
	d := runnersvc.NewRunDefaults(s.projects.defaultStore(s.t), projects, nil, runners)
	d.SetRepoRoutes(routes)
	return d
}

// changes is the hub's wiring of the two services, with the starts recorded.
type changes struct {
	*site
	ctx      context.Context
	routes   *eventsvc.RouteService
	defaults *runnersvc.RunDefaults
	started  []string
}

func newChanges(t *testing.T) *changes {
	t.Helper()
	c := &changes{site: newSite(t, installs{"alice"}, "alice"), ctx: tenant.Set(context.Background(), "alice")}
	project := &projectmodel.Project{ID: c.pid["alice"], TenantID: "alice", Key: "DEMO"}
	c.routes = c.routeService(project)
	c.defaults = c.runDefaults(project, c.routes)
	hook := tierrefresh.NewRepoChange(tierwire.ProjectReposOver(c.rows, c.site.routes), func(_ context.Context, r string) error {
		c.started = append(c.started, r)
		return nil
	}, zap.NewNop())
	c.routes.OnRepoChange(hook.Project)
	c.defaults.OnRepoChange(hook.Project)
	return c
}

// begun returns what was started since the last call. No change asks GitHub.
func (c *changes) begun() []string {
	c.t.Helper()
	assert.Zero(c.t, c.gh.calls, "a request asked GitHub")
	out := c.started
	c.started = nil
	return out
}

func (c *changes) setDefault(repo, mode string) {
	c.t.Helper()
	require.NoError(c.t, c.defaults.Set(c.ctx, &runnersvc.DefaultsInput{ProjectKey: "DEMO", Repo: repo, Mode: mode}))
}

func TestRepoChange_DefaultRepo(t *testing.T) {
	c := newChanges(t)
	_, _, err := c.routes.AddRepo(c.ctx, c.pid["alice"].Hex(), "github.com/acme/tools", "")
	require.NoError(t, err)
	assert.Empty(t, c.begun(), "two repos and no default: the project has no repo")

	c.setDefault(repo, "")
	assert.Equal(t, []string{repo}, c.begun())
	c.setDefault(repo, runnermodel.ModeAuto)
	assert.Empty(t, c.begun(), "another default changed")
	c.setDefault("acme/tools", runnermodel.ModeAuto)
	assert.Equal(t, []string{"acme/tools"}, c.begun())
	require.NoError(t, c.defaults.Clear(c.ctx, "DEMO", runnermodel.DangerChoice{}))
	assert.Empty(t, c.begun(), "no repo again")
}

func TestRepoChange_Routes(t *testing.T) {
	c := newChanges(t)
	pid := c.pid["alice"].Hex()
	require.NoError(t, c.routes.RemoveRepo(c.ctx, pid, "github.com/"+repo))
	assert.Empty(t, c.begun(), "the last repo is gone")

	r, err := c.routes.ProposeRepo(c.ctx, pid, "github.com/"+repo, "", "an agent")
	require.NoError(t, err)
	assert.Empty(t, c.begun(), "a pending repo is not used")
	_, _, err = c.routes.ConfirmRepo(c.ctx, pid, r.ID.Hex())
	require.NoError(t, err)
	assert.Equal(t, []string{repo}, c.begun())

	second, _, err := c.routes.AddRepo(c.ctx, pid, "github.com/acme/tools", "")
	require.NoError(t, err)
	_, _, err = c.routes.AddDirectory(c.ctx, pid, "/work/demo")
	require.NoError(t, err)
	assert.Empty(t, c.begun())
	require.NoError(t, c.routes.DeleteRoute(c.ctx, pid, second.ID.Hex()))
	assert.Equal(t, []string{repo}, c.begun(), "one repo is left, so it is the project's")
	_, _, err = c.routes.AddRepo(c.ctx, pid, "github.com/acme/tools", "")
	require.NoError(t, err)
	require.NoError(t, c.routes.RemoveRepo(c.ctx, pid, "github.com/acme/tools"))
	assert.Equal(t, []string{repo}, c.begun(), "the same by the name of the repo")

	// The started workflow writes the row.
	c.refresh()
	assert.Equal(t, []string{"old"}, c.tierOf("alice"))
}

// aliceOwns is GitHub's answer to the person who connects the App.
type aliceOwns struct{}

func (aliceOwns) IsMember(context.Context, string, string) (bool, error) { return true, nil }

func (aliceOwns) UserInstallations(context.Context, string) (string, []ghinstall.UserInstallation, error) {
	return "alice", []ghinstall.UserInstallation{{ID: 42, AccountLogin: "acme", IsOwner: true}}, nil
}

func TestBind_StartsEveryRepoOfTheTenant(t *testing.T) {
	s := newSite(t, installs{"alice"}, "alice")
	ctx := tenant.Set(context.Background(), "alice")
	second, bobs := bson.NewObjectID(), bson.NewObjectID()
	all := []*projectmodel.Project{{ID: s.pid["alice"], TenantID: "alice"}, {ID: second, TenantID: "alice"}, {ID: bobs, TenantID: "bob"}}
	s.projects.insert(tenant.Set(context.Background(), "bob"),
		&agentmodel.Route{ProjectID: bobs, Kind: agentmodel.RouteGitRemote, Pattern: "github.com/bob/app"})
	for id, name := range map[bson.ObjectID]string{s.pid["alice"]: repo, second: "acme/tools"} {
		p := &projectmodel.Project{ID: id, TenantID: "alice", Key: "K" + id.Hex()[20:]}
		routes := s.routeService(p)
		if id == second {
			_, _, err := routes.AddRepo(ctx, id.Hex(), "github.com/"+name, "")
			require.NoError(t, err)
		}
		require.NoError(t, s.runDefaults(p, routes).Set(ctx, &runnersvc.DefaultsInput{ProjectKey: p.Key, Repo: name}))
	}

	var started []string
	refresh := &tierrefresh.Activity{Uses: s.uses(all), Log: zap.NewNop(), Start: func(_ context.Context, r string) error {
		started = append(started, r)
		return nil
	}}
	binder, err := ghinstall.New(installations(t), aliceOwns{}, installmocks.NewLending(t), aliceOwns{}, zap.NewNop())
	require.NoError(t, err)
	binder.OnBound(refresh.StartTenant)

	_, err = binder.Bind(ctx, 7, "code")
	require.ErrorIs(t, err, ghinstall.ErrNoAccess)
	assert.Empty(t, started, "nothing was bound")
	_, err = binder.Bind(ctx, 42, "code")
	require.NoError(t, err)
	assert.Equal(t, []string{repo, "acme/tools"}, started)

	started = nil
	_, err = binder.Bind(tenant.Set(context.Background(), "bob"), 42, "code")
	require.ErrorIs(t, err, ghinstall.ErrAlreadyBound)
	assert.Empty(t, started)
}

// The row says "no access" until the App is bound; the refresh after that reads the file.
func TestBind_TheFileIsReadableAfterIt(t *testing.T) {
	bound := installs{"nobody"}
	s := newSite(t, bound, "alice")
	s.refresh()
	require.Equal(t, tasktier.ReadError, s.row("alice").State)
	bound[0] = "alice"
	s.refresh()
	assert.Empty(t, s.row("alice").Problem)
	assert.Equal(t, []string{"old"}, s.tierOf("alice"))
}

// installations keeps the bindings of GitHub App installations.
func installations(t *testing.T) *installmocks.Storage {
	bound := map[int64]string{}
	m := installmocks.NewStorage(t)
	m.EXPECT().Tenants(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id int64) ([]string, error) {
		if owner, ok := bound[id]; ok {
			return []string{owner}, nil
		}
		return nil, nil
	}).Maybe()
	m.EXPECT().Save(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, in *ghinstall.Installation) error {
		bound[in.InstallationID] = in.TenantID
		return nil
	}).Maybe()
	return m
}
