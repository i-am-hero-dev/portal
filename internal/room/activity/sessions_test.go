package activity_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/room"
	"iamhero.dev/internal/room/activity"
	"iamhero.dev/internal/room/model"
	"iamhero.dev/internal/room/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// everySession is a list that forgot to ask whose the sessions are.
type everySession struct{ agentevent.SessionList }

func (everySession) ListSessions(context.Context) ([]eventmodel.SessionRow, error) {
	return []eventmodel.SessionRow{sessionOf("alice"), sessionOf("bob")}, nil
}

func (everySession) GetSession(_ context.Context, id string) (*eventmodel.SessionRow, error) {
	r := sessionOf(id)
	return &r, nil
}

func (everySession) SessionsByIDs(_ context.Context, ids []string) ([]eventmodel.Session, error) {
	out := make([]eventmodel.Session, len(ids))
	for i, id := range ids {
		out[i] = sessionOf(id).Session
	}
	return out, nil
}

func sessionOf(who string) eventmodel.SessionRow {
	return eventmodel.SessionRow{Session: eventmodel.Session{SessionID: who, TenantID: "team", OwnerID: who}}
}

type anyRoom struct{}

func (anyRoom) Resolve(context.Context, model.Ref) error { return nil }

type bothActive struct{}

func (bothActive) RoomSessions(context.Context, model.Ref, time.Time) ([]model.Hit, error) {
	return []model.Hit{{Session: "alice", Room: "DEMO", Why: model.WhyWorkedInRepo}, {Session: "bob", Room: "DEMO", Why: model.WhyWorkedInRepo}}, nil
}

func (bothActive) SessionRooms(context.Context, string, time.Time) ([]model.Hit, error) { return nil, nil }

type lineStore struct{ room.Storage }

func (lineStore) Insert(context.Context, *model.Line) error { return nil }

func (lineStore) RoomMemberships(context.Context, string) ([]model.Membership, error) { return nil, nil }

func (lineStore) MarkDelivered(context.Context, string, bson.ObjectID, string) error { return nil }

type told struct{ sessions []string }

func (n *told) NotifyRoom(_ context.Context, session, _, _, _ string) error {
	n.sessions = append(n.sessions, session)
	return nil
}

// Both members have an open session in the room. What bob writes on the page
// goes as "request from the owner" to his session only, even when the session
// list itself does not tell people apart.
func TestSharedTenant_OwnerLineReachesOnesOwnSessionsOnly(t *testing.T) {
	bob := actor.WithOwner(tenant.Set(context.Background(), "team"), "bob")
	sessions := activity.Sessions{List: everySession{}, Store: everySession{}}
	notes := &told{}
	svc, err := service.New(service.Config{Storage: lineStore{}, Resolver: anyRoom{}, Activity: bothActive{}, Sessions: sessions, Notifier: notes})
	require.NoError(t, err)
	_, dlv, err := svc.PostAsOwner(bob, &room.OwnerInput{Room: "DEMO", Text: "run the tests"})
	require.NoError(t, err)
	assert.Equal(t, []string{"bob"}, notes.sessions)
	assert.Equal(t, 1, dlv.Members)

	recent, err := sessions.Recent(bob)
	require.NoError(t, err)
	require.Len(t, recent, 1)
	assert.Equal(t, "bob", recent[0].ID)
}
