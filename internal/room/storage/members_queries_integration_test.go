//go:build integration

package storage_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	eventstore "iamhero.dev/internal/agentevent/storage"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/room/activity"
	roommocks "iamhero.dev/internal/room/mocks"
	"iamhero.dev/internal/room/service"
	roomstore "iamhero.dev/internal/room/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/mg/mgtest"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

type oneProject struct{ id bson.ObjectID }

func (p oneProject) List(context.Context) ([]*projectmodel.Project, error) {
	return []*projectmodel.Project{{ID: p.id, Key: "DEMO"}}, nil
}

// The panel reads the members again on every line, so the number of queries
// must not depend on how many sessions are in the room.
func TestMembers_SameQueriesForAnyNumberOfSessions(t *testing.T) {
	const dbName = "room_members_queries"
	ses := dockermongo.SharedSession(t, dbName)
	events, lines := eventstore.NewMongoStorage(ses), roomstore.New(ses)
	require.NoError(t, events.EnsureIndexes(context.Background()))
	require.NoError(t, lines.EnsureIndexes(context.Background()))
	project, now := oneProject{bson.NewObjectID()}, utc.Now()
	rooms := roommocks.NewResolver(t)
	rooms.EXPECT().Resolve(mock.Anything, mock.Anything).Return(nil)
	svc, err := service.New(service.Config{
		Storage: lines, Resolver: rooms,
		Activity: &activity.Activity{Events: events, Projects: project},
		Sessions: activity.Sessions{Store: events},
	})
	require.NoError(t, err)

	count := func(who string, n int) int64 {
		ctx := tenant.Set(context.Background(), who)
		add := func(id, owner string, closed bool, i int) {
			task := bson.NewObjectID()
			_, insErr := ses.Collection("agent_sessions").InsertOne(ctx, bson.M{"tenantID": owner, "sessionID": id, "name": "n-" + id, "machine": "laptop", "taskID": task, "taskKey": "DEMO-1", "closed": closed, "lastEventAt": now})
			require.NoError(t, insErr)
			if i%2 == 0 { // half of them hold a task, half joined
				_, insErr = ses.Collection("agent_session_tasks").InsertOne(ctx, bson.M{"tenantID": who, "sessionID": id, "taskID": task, "taskKey": "DEMO-1", "from": now.Add(-time.Hour)})
				require.NoError(t, insErr)
				return
			}
			require.NoError(t, lines.SetMembership(ctx, "DEMO", id, true, now))
		}
		for i := range n {
			add(fmt.Sprintf("%s-%02d", who, i), who, false, i)
		}
		add(who+"-ended", who, true, 1)
		add(who+"-foreign", "mallory", false, 1)
		require.NoError(t, lines.SetMembership(ctx, "DEMO", who+"-unknown", true, now))

		ctx, stats := mg.WithOpStats(ctx)
		got, listErr := svc.Members(ctx, "DEMO")
		require.NoError(t, listErr)
		require.Len(t, got, n, "ended, unknown and other people's sessions are not members")
		assert.Equal(t, "laptop", got[0].Machine)
		assert.Equal(t, "n-"+got[0].Session, got[0].Name)
		return stats.Ops()
	}
	two, twenty := count("alice", 2), count("bob", 20)
	assert.Positive(t, two)
	assert.Equal(t, two, twenty)
	t.Logf("%d queries", twenty)

	ops := mgtest.Profile(t, ses.Collection("x").Database(), "agent_sessions", func() {
		_, err = events.SessionsByIDs(tenant.Set(context.Background(), "bob"), []string{"bob-01", "bob-02"})
		require.NoError(t, err)
	})
	mgtest.RequireIndex(t, ops, "tenantID: 1, sessionID: 1")
}
