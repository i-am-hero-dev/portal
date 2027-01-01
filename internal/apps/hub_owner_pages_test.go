package apps

import (
	"context"
	"net/http"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	agentmsgmocks "iamhero.dev/internal/agentmsg/mocks"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	tokenmocks "iamhero.dev/internal/apitoken/mocks"
	tokenmodel "iamhero.dev/internal/apitoken/model"
	appmocks "iamhero.dev/internal/apps/mocks"
	authapi "iamhero.dev/internal/auth/handlers/api"
	authmocks "iamhero.dev/internal/auth/mocks"
	authviews "iamhero.dev/internal/auth/views"
	projectmocks "iamhero.dev/internal/project/mocks"
	runnerhandlers "iamhero.dev/internal/runner/handlers"
	runnermocks "iamhero.dev/internal/runner/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/vault"
	"iamhero.dev/pkg/utc"
)

const aliceSession = "alice-session-1"

// In a shared tenant a person's keys, vaults, machines and sessions are theirs:
// each page asks for those of who is signed in, and only alice has any.
func TestSharedTenant_WhatIsTheOwnersAlone(t *testing.T) {
	log := zap.NewNop()
	alice, bob := as("team", "alice"), as("team", "bob")

	tokens, areas := tokenmocks.NewService(t), projectmocks.NewService(t)
	tokens.EXPECT().List(alice).Return([]*tokenmodel.Token{{ID: bson.NewObjectID(), Name: "alice-key"}}, nil)
	tokens.EXPECT().List(bob).Return(nil, nil)
	vaults := appmocks.NewVaultAdmin(t)
	vaults.EXPECT().List(alice).Return([]*vault.Vault{{Name: "alice-notes"}}, nil)
	vaults.EXPECT().List(bob).Return(nil, nil)
	machines := runnermocks.NewService(t)
	machines.EXPECT().List(alice).Return([]*runnermodel.Runner{{ID: bson.NewObjectID(), Name: "alice-laptop", OwnerID: "alice"}}, nil)
	machines.EXPECT().List(bob).Return(nil, nil)
	for _, who := range []any{alice, bob} {
		tokens.EXPECT().CountRevoked(who).Return(0, nil)
		areas.EXPECT().Areas(who).Return(nil, nil)
		machines.EXPECT().CountRevoked(who).Return(0, nil)
	}

	now := utc.Now()
	session := eventmodel.Session{SessionID: aliceSession, Cwd: "/work/alice-folder", LastEventAt: now, ChannelSeenAt: &now}
	m := newSessionMocks(t)
	for _, who := range []any{alice, bob} {
		m.quiet(who)
		m.projects.EXPECT().BriefByTenant(who).Return(nil, nil)
		m.events.EXPECT().ActivityOf(who, mock.Anything, mock.Anything).Return(nil, nil)
	}
	m.events.EXPECT().RecentSessions(alice, mock.Anything, agentevent.MaxRecentSessions).Return([]eventmodel.Session{session}, nil)
	m.events.EXPECT().RecentSessions(bob, mock.Anything, agentevent.MaxRecentSessions).Return(nil, nil)
	// What the answer to a sent message reads; bob never gets that far.
	m.events.EXPECT().FindSession(alice, aliceSession).Return(&session, nil)
	m.events.EXPECT().SessionEvents(alice, aliceSession, agentevent.SessionLogLines).Return(nil, nil)

	finder, messages := agentmsgmocks.NewSessionFinder(t), agentmsgmocks.NewStorage(t)
	finder.EXPECT().FindSession(alice, aliceSession).Return(&session, nil)
	finder.EXPECT().FindSession(bob, aliceSession).Return(nil, agentevent.ErrSessionNotFound)
	var mu sync.Mutex
	var stored []*agentmsg.Message
	messages.EXPECT().Insert(alice, mock.Anything).RunAndReturn(func(_ context.Context, msg *agentmsg.Message) error {
		mu.Lock()
		defer mu.Unlock()
		stored = append(stored, msg)
		return nil
	})
	messages.EXPECT().RecentForSessions(alice, []string{aliceSession}, mock.Anything).Return(nil, nil)
	inbox, err := agentmsgsvc.New(agentmsgsvc.Config{Storage: messages, Tasks: agentmsgmocks.NewTaskReader(t), Sessions: finder, Logger: log})
	require.NoError(t, err)

	app := signedInApp("team")
	registerTokens(app, &routeDeps{tokenSvc: tokens, projSvc: areas}, log)
	runnerhandlers.New(machines, "https://hub.example", log).RegisterProtectedRoutes(app)
	registerSessionRoutes(app, m.deps(), inbox, nil, nil, log)
	view := authapi.NewViewHandler(authmocks.NewAuthService(t), authviews.EnabledProviders{})
	view.SetVaults(profileVaults{svc: vaults, hub: "https://hub.example"})
	view.RegisterProtectedRoutes(app) // last: its middlewares apply to what follows

	for path, secret := range map[string]string{
		"/settings/tokens": "alice-key", "/profile/vaults": "alice-notes",
		"/settings/runners": "alice-laptop", "/sessions": aliceSession,
	} {
		code, mine := call(t, app, http.MethodGet, path, "alice", "")
		require.Equal(t, http.StatusOK, code, "%s %s", path, mine)
		assert.Contains(t, mine, secret, "the owner sees it on %s", path)
		code, theirs := call(t, app, http.MethodGet, path, "bob", "")
		require.Equal(t, http.StatusOK, code, "%s %s", path, theirs)
		assert.NotContains(t, theirs, secret, "the joiner does not on %s", path)
	}

	const send = "/sessions/" + aliceSession + "/messages"
	code, body := call(t, app, http.MethodPost, send, "alice", "text=hello")
	assert.Equal(t, http.StatusOK, code, body)
	code, body = call(t, app, http.MethodPost, send, "bob", "text=hello")
	assert.Equal(t, http.StatusNotFound, code, body)
	require.Len(t, stored, 1, "only the owner's message was stored")
	assert.Equal(t, aliceSession, stored[0].SessionID)
	assert.Equal(t, "hello", stored[0].Text)
	assert.Equal(t, "team", stored[0].TenantID)
}
