package apps

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	eventsvc "iamhero.dev/internal/agentevent/service"
	agentmsgmocks "iamhero.dev/internal/agentmsg/mocks"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/utc"
)

// Wired the way the hub wires them, the Sessions page, the details of a session
// in no project (they offer every project) and the panel of a project read
// projects without their long texts only: the reader has no other read.
func TestSessionPages_ReadNoProjectText(t *testing.T) {
	log, alice := zap.NewNop(), as("alice", "alice")
	p := &projectmodel.Project{ID: bson.NewObjectID(), TenantID: "alice", Name: "Demo project", Key: "DEMO"}
	now := utc.Now()
	stray := eventmodel.Session{SessionID: "stray", Cwd: "/work/elsewhere", LastEventAt: now}

	m := newSessionMocks(t)
	m.quiet(alice)
	m.projects.EXPECT().BriefByTenant(alice).Return([]*projectmodel.Project{p}, nil)
	m.projects.EXPECT().BriefByID(alice, p.ID).Return(p, nil)
	m.events.EXPECT().RecentSessions(alice, mock.Anything, agentevent.MaxRecentSessions).Return([]eventmodel.Session{stray}, nil)
	m.events.EXPECT().FindSession(alice, "stray").Return(&stray, nil)
	m.events.EXPECT().SessionsByIDs(alice, []string{"demo-session"}).Return([]eventmodel.Session{{SessionID: "demo-session", LastEventAt: now}}, nil)
	m.events.EXPECT().ActivityOf(alice, mock.Anything, mock.Anything).Return(nil, nil)
	m.events.EXPECT().SessionEvents(alice, "stray", agentevent.SessionLogLines).Return(nil, nil)

	messages := agentmsgmocks.NewStorage(t)
	messages.EXPECT().RecentForSessions(alice, []string{"stray"}, mock.Anything).Return(nil, nil)
	inbox, err := agentmsgsvc.New(agentmsgsvc.Config{Storage: messages, Tasks: agentmsgmocks.NewTaskReader(t), Logger: log})
	require.NoError(t, err)
	d := m.deps()
	panel := eventmocks.NewProjectSessionStorage(t)
	panel.EXPECT().ProjectSessions(alice, p.ID, mock.Anything, agentevent.MaxProjectSessions).
		Return([]eventmodel.ProjectSession{{SessionID: "demo-session"}}, nil)
	routes, err := eventsvc.NewRouteService(eventsvc.RouteConfig{
		Storage: eventmocks.NewRouteStorage(t), Sessions: panel, Projects: d.projects, Tasks: eventmocks.NewTaskResolver(t), Logger: log,
	})
	require.NoError(t, err)

	app := signedInApp("alice")
	d.projectPanel(routes).RegisterRoutes(app)
	registerSessionRoutes(app, d, inbox, nil, routes, log)

	for path, want := range map[string]string{
		"/sessions":              "stray",
		"/sessions/stray/detail": "DEMO · Demo project",
		"/projects/" + p.ID.Hex() + "/agent-sessions": "demo-session",
	} {
		code, body := call(t, app, http.MethodGet, path, "alice", "")
		require.Equal(t, http.StatusOK, code, "%s %s", path, body)
		assert.Contains(t, body, want, path)
	}
}
