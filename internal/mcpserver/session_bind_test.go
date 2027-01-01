package mcpserver_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// DEMO-1 is claimed from the claude process "7-100", which runs bbbbbbbb-film.
func TestClaimAndRelease_NotForAnotherSession(t *testing.T) {
	o := ownRig(t)
	o.task.Status = taskmodel.StatusInProgress
	var claims, releases int
	o.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string, time.Duration, string) (*taskmodel.Task, error) {
			claims++
			return o.task, nil
		}).Maybe()
	o.tasks.Service.EXPECT().Release(mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string) (*taskmodel.Task, error) { releases++; return o.task, nil }).Maybe()
	// The links that were bound, with the claim each was bound under, and the ended ones.
	var bound, closed []string
	var claimIDs []bson.ObjectID
	links := mocks.NewSessionBinder(t)
	links.EXPECT().BindInterval(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, sid string, of eventmodel.Binding, _ time.Time) error {
			bound, claimIDs = append(bound, sid), append(claimIDs, of.ID)
			return nil
		}).Maybe()
	ends := mocks.NewSessionReleaser(t)
	ends.EXPECT().EndTask(mock.Anything, mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(_ context.Context, sid string, _ eventmodel.Binding, _ time.Time) error {
			closed = append(closed, sid)
			return nil
		}).Maybe()
	o.cfg.SessionBinder, o.cfg.SessionReleaser = links, ends
	s := mcpserver.Bare(&o.cfg)
	claim := func(caller, session string) error {
		_, _, err := mcpserver.ClaimTask(s, mcpserver.CtxOf(caller), nil, mcpserver.ClaimIn{TaskKey: "DEMO-1", SessionID: session})
		return err
	}
	release := func(caller, session string) error {
		_, _, err := mcpserver.ReleaseTask(s, mcpserver.CtxOf(caller), nil, mcpserver.ReleaseIn{TaskKey: "DEMO-1", SessionID: session})
		return err
	}
	passes := []struct{ caller, session, why string }{
		{"tok#7-100-5", "bbbbbbbb-film", "its own session, on a task of another project"},
		{"tok#7-100-5", "aaaaaaaa-demo", "that session does not say what its calls are named"},
		{"tok", "cccccccc-other", "a client that does not name its session is believed"},
		{"tok#7-100-5", "not-reported", "no hook has reported it"},
		{"new#7-100-5", "bbbbbbbb-film", "its own session after a new login"},
		{"tok#7-300-5", "cccccccc-other", "resumed in a process its hook did not report: maybe its own"},
	}
	for _, p := range passes {
		require.NoError(t, claim(p.caller, p.session), p.why)
		require.NoError(t, release(p.caller, p.session), p.why)
	}
	require.NoError(t, claim("tok#7-100-5", ""))
	require.NoError(t, release("tok#7-100-5", ""))
	want := []string{"bbbbbbbb-film", "aaaaaaaa-demo", "cccccccc-other", "not-reported", "bbbbbbbb-film", "cccccccc-other"}
	require.Equal(t, want, bound)
	require.Equal(t, want, closed)
	assert.NotContains(t, claimIDs, bson.NilObjectID)
	assert.Len(t, slices.Compact(claimIDs), len(want), "every claim binds anew")

	err := claim("tok#7-100-5", " cccccccc-other ")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "session cccccccc-other is not your session. The task was not claimed.")
	require.ErrorContains(t, err, "or leave session_id out")
	require.ErrorContains(t, release("tok#7-100-5", "cccccccc-other"), "is not your session. The task was not released.")
	_, _, err = mcpserver.RequestWork(s, mcpserver.CtxOf("tok#7-100-5"), nil, mcpserver.RequestWorkIn{SessionID: "cccccccc-other", Slots: 1})
	require.ErrorContains(t, err, "is not your session. Nothing was queued.")
	o.cfg.Sessions = mcpserver.UnreadableSessions(t, errors.New("db down"))
	s = mcpserver.Bare(&o.cfg)
	require.ErrorContains(t, claim("tok#7-100-5", "bbbbbbbb-film"), "db down")

	assert.Equal(t, 7, claims, "a refused claim is not stored")
	assert.Equal(t, 7, releases)
	assert.Equal(t, want, bound, "and links nobody")
	assert.Equal(t, want, closed, "and ends nobody's interval")
}

// A task is not filed as made by another agent's session; an id that nobody has
// reported leaves the creator as the key alone, and the answer says so.
func TestAsCreator(t *testing.T) {
	s := ownRig(t).s
	_, _, err := mcpserver.AsCreator(s, mcpserver.CtxOf("tok#7-100-5"), "cccccccc-other")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	require.ErrorContains(t, err, "Nothing was created")
	_, note, err := mcpserver.AsCreator(s, mcpserver.CtxOf("tok"), "not-reported")
	require.NoError(t, err)
	assert.Contains(t, note, "not-reported")
	_, note, err = mcpserver.AsCreator(s, mcpserver.CtxOf("tok#7-100-5"), "bbbbbbbb-film")
	require.NoError(t, err)
	assert.Empty(t, note)
}
