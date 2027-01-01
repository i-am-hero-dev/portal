//go:build integration

package storage_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/internal/agentevent/storage"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

// Two members of one tenant: whatever one's sessions store, the other can not
// list, read or change, except that an agent works on a shared task.
func TestSharedTenant_SessionsAreOnePersons(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	bg := context.Background()
	ses := container.Session("test_agentevents_shared")
	require.NoError(t, ses.Connect(bg))
	t.Cleanup(func() { _ = ses.Client().Disconnect(bg) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(bg))

	alice := actor.WithOwner(tenant.Set(bg, "team"), "alice")
	bob := actor.WithOwner(tenant.Set(bg, "team"), "bob")
	task := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1"}
	svc, err := service.New(service.Config{Storage: store, Intervals: store, Tasks: oneTask{task}, Logger: zap.NewNop()})
	require.NoError(t, err)
	ingest := func(ctx context.Context, event, tool string) error {
		_, err := svc.Ingest(ctx, &agentevent.IngestInput{Payload: hook(event, tool, "DEMO-1"), Machine: "alice-laptop"})
		return err
	}
	require.NoError(t, ingest(alice, "PostToolUse", model.ToolClaimTask))
	require.NoError(t, ingest(alice, "PostToolUse", "Bash"))
	require.NoError(t, store.ApplySession(alice, &model.SessionUpdate{SessionID: "s1", TokenID: "tok", MCPCaller: "tok#7-100-5", At: time.Now()}))
	since := time.Now().Add(-time.Hour)

	t.Run("the session", func(t *testing.T) {
		mine, err := store.FindSession(alice, "s1")
		require.NoError(t, err)
		assert.Equal(t, "alice", mine.OwnerID)

		_, err = store.FindSession(bob, "s1")
		require.ErrorIs(t, err, agentevent.ErrSessionNotFound)
		mine, err = store.FindMCPSession(alice, "tok#7-100-5")
		require.NoError(t, err)
		assert.Equal(t, "s1", mine.SessionID)
		_, err = store.FindMCPSession(bob, "tok#7-100-5")
		require.ErrorIs(t, err, agentevent.ErrSessionNotFound)
		list, err := store.RecentSessions(bob, since, 10)
		require.NoError(t, err)
		assert.Empty(t, list)
		byID, err := store.SessionsByIDs(bob, []string{"s1"})
		require.NoError(t, err)
		assert.Empty(t, byID)
		require.ErrorIs(t, store.SetTitle(bob, "s1", "mine now"), agentevent.ErrSessionNotFound)
		freed, err := store.ReleaseBinding(bob, "s1", task.ID)
		require.NoError(t, err)
		assert.False(t, freed)
	})

	t.Run("its id can not be taken over", func(t *testing.T) {
		require.ErrorIs(t, ingest(bob, "PostToolUse", "Bash"), agentevent.ErrSessionTaken)
		require.ErrorIs(t, store.TouchChannel(bob, "s1", time.Now()), agentevent.ErrSessionTaken)
		require.NoError(t, store.TouchChannels(bob, []string{"s1"}, time.Now()))
		s, err := store.FindSession(alice, "s1")
		require.NoError(t, err)
		assert.Nil(t, s.ChannelSeenAt)
		assert.Equal(t, "alice", s.OwnerID)
	})

	t.Run("its task intervals", func(t *testing.T) {
		other := model.Binding{TaskID: bson.NewObjectID(), TaskKey: "DEMO-2"}
		require.ErrorIs(t, store.BindInterval(bob, "s1", other, time.Now()), agentevent.ErrSessionTaken)
		require.ErrorIs(t, store.CloseIntervals(bob, "s1", time.Now()), agentevent.ErrSessionTaken)
		require.ErrorIs(t, store.AddReviewInterval(bob, "s1", other, time.Now(), time.Now()), agentevent.ErrSessionTaken)
		ivs, err := store.IntervalsForSession(alice, "s1")
		require.NoError(t, err)
		require.Len(t, ivs, 1)
		assert.Nil(t, ivs[0].To)
		ivs, err = store.IntervalsForSession(bob, "s1")
		require.NoError(t, err)
		assert.Empty(t, ivs, "which tasks it worked on, and when")
		require.NoError(t, store.BindInterval(bob, "not-reported-yet", other, time.Now()))
	})

	t.Run("the project's sessions", func(t *testing.T) {
		project := bson.NewObjectID()
		_, err := ses.Collection("agent_events").UpdateMany(bg, bson.D{{Key: "ownerID", Value: "alice"}},
			bson.D{{Key: "$set", Value: bson.D{{Key: "projectID", Value: project}}}})
		require.NoError(t, err)
		require.NoError(t, store.RecountSessions(alice, project, []string{"s1"}))
		mine, err := store.ProjectSessions(alice, project, since, 10)
		require.NoError(t, err)
		assert.Len(t, mine, 1)
		theirs, err := store.ProjectSessions(bob, project, since, 10)
		require.NoError(t, err)
		assert.Empty(t, theirs)
		ids, err := store.SessionProjects(bob, "s1", since)
		require.NoError(t, err)
		assert.Empty(t, ids)
	})

	t.Run("what it did", func(t *testing.T) {
		mine, err := svc.FeedFor(alice, task.ID)
		require.NoError(t, err)
		assert.Len(t, mine.Recent, 2)
		theirs, err := svc.FeedFor(bob, task.ID)
		require.NoError(t, err)
		assert.Empty(t, theirs.Recent)
		assert.Nil(t, theirs.Prompt)
		assert.Len(t, theirs.Beats, 2, "that somebody works on the task is shared")
	})

	t.Run("liveness of a shared task names nothing", func(t *testing.T) {
		mine, err := svc.LivenessFor(alice, []bson.ObjectID{task.ID})
		require.NoError(t, err)
		assert.Equal(t, "alice-laptop", mine[task.ID].Machine)
		assert.True(t, mine[task.ID].NoChannel)
		theirs, err := svc.LivenessFor(bob, []bson.ObjectID{task.ID})
		require.NoError(t, err)
		l := theirs[task.ID]
		assert.Equal(t, model.LivenessActive, l.State)
		assert.Equal(t, 1, l.Sessions)
		assert.Empty(t, l.Machine+l.Name+l.LastTool)
		assert.False(t, l.NoChannel, "not a session bob could set up")
	})

	t.Run("the transcript", func(t *testing.T) {
		at := time.Now().UTC().Truncate(time.Millisecond)
		doc := &model.Transcript{SessionID: "s1", Machine: "alice-laptop", StartedAt: at, LastAt: at, UpdatedAt: at,
			Turns: []model.Turn{{Role: "user", Text: "secret"}}, TurnTimes: []time.Time{at}}
		require.NoError(t, store.UpsertTranscript(alice, doc))

		_, err := store.FindTranscript(bob, "s1")
		require.ErrorIs(t, err, agentevent.ErrTranscriptNotFound)
		_, err = store.TurnsRange(bob, "s1", 0, 5)
		require.ErrorIs(t, err, agentevent.ErrTranscriptNotFound)
		list, err := store.TranscriptsBySessions(bob, []string{"s1"})
		require.NoError(t, err)
		assert.Empty(t, list)

		later := *doc
		later.LastAt, later.Turns = at.Add(time.Hour), []model.Turn{{Role: "user", Text: "forged"}}
		require.ErrorIs(t, store.UpsertTranscript(bob, &later), agentevent.ErrSessionTaken)
		turns, err := store.TurnsRange(alice, "s1", 0, 5)
		require.NoError(t, err)
		require.Len(t, turns, 1)
		assert.Equal(t, "secret", turns[0].Text)

		used, err := store.UsageBySessions(bob, []string{"s1"}, model.UsageRange{})
		require.NoError(t, err)
		assert.Len(t, used, 1, "what a shared task cost is shared")
	})

	t.Run("a waiting upload", func(t *testing.T) {
		up := &model.TranscriptUpload{SessionID: "s1", Body: []byte("{}"), UploadedAt: time.Now()}
		require.NoError(t, store.PutUpload(alice, up))
		require.ErrorIs(t, store.PutUpload(bob, &model.TranscriptUpload{SessionID: "s1", Body: []byte("{}")}), agentevent.ErrSessionTaken)
		_, err := store.FindUpload(bob, "s1", up.Version)
		require.ErrorIs(t, err, agentevent.ErrUploadNotFound)
		require.NoError(t, store.DeleteUpload(bob, "s1", up.Version))
		_, err = store.FindUpload(alice, "s1", up.Version)
		require.NoError(t, err)
	})
}

// A folder is on one person's machine; a repo belongs to the project.
func TestSharedTenant_FolderRulesAreOnePersons(t *testing.T) {
	if testing.Short() {
		t.Skip()
	}
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	bg := context.Background()
	ses := container.Session("test_agentroutes_shared")
	require.NoError(t, ses.Connect(bg))
	t.Cleanup(func() { _ = ses.Client().Disconnect(bg) })
	store := storage.NewMongoStorage(ses)
	require.NoError(t, store.EnsureIndexes(bg))

	alice := actor.WithOwner(tenant.Set(bg, "team"), "alice")
	bob := actor.WithOwner(tenant.Set(bg, "team"), "bob")
	project := bson.NewObjectID()
	add := func(ctx context.Context, kind, pattern string) (*model.Route, error) {
		r, rerr := model.NewRoute(kind, pattern)
		require.NoError(t, rerr)
		r.ID, r.ProjectID, r.ProjectKey = bson.NewObjectID(), project, "DEMO"
		return r, store.InsertRoute(ctx, r)
	}
	folder, err := add(alice, model.RouteCwdPrefix, "/home/dev/notes")
	require.NoError(t, err)
	repo, err := add(alice, model.RouteGitRemote, "github.com/acme/app")
	require.NoError(t, err)

	seen, err := store.ListRoutes(bob)
	require.NoError(t, err)
	require.Len(t, seen, 1)
	assert.Equal(t, repo.ID, seen[0].ID, "the repo is shared, the folder is not listed")
	require.ErrorIs(t, store.DeleteRoute(bob, project, folder.ID), agentevent.ErrRouteNotFound)

	_, err = add(bob, model.RouteCwdPrefix, "/home/dev/notes")
	require.NoError(t, err, "the same path on bob's machine is his own rule")
	_, err = add(bob, model.RouteGitRemote, "github.com/acme/app")
	require.ErrorIs(t, err, agentevent.ErrRouteExists, "a repo is still added once")
	_, err = add(alice, model.RouteCwdPrefix, "/home/dev/notes")
	require.ErrorIs(t, err, agentevent.ErrRouteExists)

	elsewhere := model.Route{ProjectID: bson.NewObjectID(), Kind: model.RouteCwdPrefix, Pattern: "/home/dev/notes"}
	require.NoError(t, store.InsertRoute(alice, &elsewhere), "one folder may serve two projects")
	elsewhere = model.Route{ProjectID: bson.NewObjectID(), Kind: model.RouteGitRemote, Pattern: "github.com/acme/app"}
	require.ErrorIs(t, store.InsertRoute(alice, &elsewhere), agentevent.ErrRouteExists, "a repo may not")

	// A rule from before shared tenants names no owner: the tenant's person keeps it.
	_, err = ses.Collection("agent_routes").InsertOne(bg, bson.D{{Key: "tenantID", Value: "alice"}, {Key: "projectID", Value: project},
		{Key: "kind", Value: model.RouteCwdPrefix}, {Key: "pattern", Value: "/home/dev/old"}})
	require.NoError(t, err)
	home := actor.WithOwner(tenant.Set(bg, "alice"), "alice")
	own, err := store.ListRoutes(home)
	require.NoError(t, err)
	assert.Len(t, own, 1)
	_, err = add(home, model.RouteCwdPrefix, "/home/dev/old")
	require.ErrorIs(t, err, agentevent.ErrRouteExists, "and it is still the only one for that folder")

	pending, err := add(alice, model.RouteCwdPrefix, "/home/dev/asked")
	require.NoError(t, err)
	_, err = ses.Collection("agent_routes").UpdateByID(bg, pending.ID, bson.D{{Key: "$set", Value: bson.D{{Key: "status", Value: model.RouteStatusPending}}}})
	require.NoError(t, err)
	_, err = store.ConfirmRoute(bob, project, pending.ID)
	require.ErrorIs(t, err, agentevent.ErrRouteNotFound)
}
