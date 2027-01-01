package service

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/utc"
)

// memberEnv is a service with fake activity, sessions and notifier.
type memberEnv struct {
	svc   *Service
	store *memStore
	act   *fakeActivity
	notes *fakeNotifier
	now   time.Time
}

func newMemberEnv(t *testing.T, sessions fakeSessions, rooms ...string) *memberEnv {
	t.Helper()
	v := visible{}
	for _, r := range rooms {
		v[r] = true
	}
	e := &memberEnv{store: newMemStore(), act: &fakeActivity{room: map[string][]model.Hit{}, session: map[string][]model.Hit{}}, notes: &fakeNotifier{}, now: utc.Now()}
	svc, err := New(Config{
		Storage: e.store, Resolver: v, Activity: e.act, Sessions: sessions, Notifier: e.notes,
		Clock: func() time.Time { return e.now },
	})
	require.NoError(t, err)
	e.svc = svc
	return e
}

// Who is a member: activity hits (held task, repo or folder route), joins,
// minus leaves, minus sessions that ended or that iamhero does not know.
func TestService_Members_Resolution(t *testing.T) {
	a, b, c, d := idOf("a"), idOf("b"), idOf("c"), idOf("d")
	sessions := fakeSessions{a: open(a, "alpha"), b: open(b, ""), c: open(c, ""), d: closedSession(d)}
	cases := []struct {
		name  string
		hits  []model.Hit
		joins map[string]bool // session -> joined (false = left)
		want  map[string][]model.Why
	}{
		{"held task", []model.Hit{{Session: a, Why: model.WhyHeldTask, Holds: true}}, nil,
			map[string][]model.Why{a: {model.WhyHeldTask}}},
		{"repo or folder route", []model.Hit{{Session: b, Why: model.WhyWorkedInRepo}}, nil,
			map[string][]model.Why{b: {model.WhyWorkedInRepo}}},
		{"joined", nil, map[string]bool{c: true},
			map[string][]model.Why{c: {model.WhyJoined}}},
		{"joined and routed has both reasons", []model.Hit{{Session: b, Why: model.WhyWorkedInRepo}}, map[string]bool{b: true},
			map[string][]model.Why{b: {model.WhyJoined, model.WhyWorkedInRepo}}},
		{"left wins over activity", []model.Hit{{Session: a, Why: model.WhyHeldTask}, {Session: b, Why: model.WhyWorkedInRepo}}, map[string]bool{a: false},
			map[string][]model.Why{b: {model.WhyWorkedInRepo}}},
		{"ended session is out", []model.Hit{{Session: d, Why: model.WhyHeldTask}}, map[string]bool{d: true}, map[string][]model.Why{}},
		{"unknown session is out", []model.Hit{{Session: "ghost", Why: model.WhyHeldTask}}, nil, map[string][]model.Why{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newMemberEnv(t, sessions, "HERO")
			e.act.room["HERO"] = tc.hits
			for id, joined := range tc.joins {
				require.NoError(t, e.store.SetMembership(ctx1, "HERO", id, joined, e.now))
			}
			got, err := e.svc.Members(ctx1, "#hero")
			require.NoError(t, err)
			have := map[string][]model.Why{}
			for _, m := range got {
				have[m.Session] = m.Why
			}
			assert.Equal(t, tc.want, have)
		})
	}
}

// Only the last 24 hours of activity count: the service asks the activity
// source for exactly that window.
func TestService_Members_AsksForTheLast24Hours(t *testing.T) {
	e := newMemberEnv(t, fakeSessions{}, "HERO")
	_, err := e.svc.Members(ctx1, "HERO")
	require.NoError(t, err)
	assert.Equal(t, e.now.Add(-24*time.Hour), e.act.since)
}

func TestService_Members_FillsNameMachineAndHolds(t *testing.T) {
	a := idOf("a")
	e := newMemberEnv(t, fakeSessions{a: open(a, "alpha")}, "HERO-1")
	e.act.room["HERO-1"] = []model.Hit{{Session: a, Why: model.WhyHeldTask, Holds: true}}
	got, err := e.svc.Members(ctx1, "HERO-1")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, "alpha", got[0].Name)
	assert.Equal(t, "m-a", got[0].Machine)
	assert.True(t, got[0].Holds)

	_, err = e.svc.Members(ctx1, "NOPE")
	assert.Equal(t, 404, errx.HTTPStatus(err), "a room that does not exist has no members")
}

func TestService_JoinLeave(t *testing.T) {
	a := idOf("a")
	e := newMemberEnv(t, fakeSessions{a: open(a, "")}, "HERO")
	require.NoError(t, e.svc.Join(ctx1, "#hero", a))
	got, err := e.svc.Members(ctx1, "HERO")
	require.NoError(t, err)
	require.Len(t, got, 1)
	assert.Equal(t, []model.Why{model.WhyJoined}, got[0].Why)

	require.NoError(t, e.svc.Leave(ctx1, "HERO", a))
	got, err = e.svc.Members(ctx1, "HERO")
	require.NoError(t, err)
	assert.Empty(t, got)

	assert.Equal(t, 404, errx.HTTPStatus(e.svc.Join(ctx1, "HERO", "ghost")), "an unknown session cannot join")
	assert.Equal(t, 404, errx.HTTPStatus(e.svc.Join(ctx1, "NOPE", a)), "an invisible room cannot be joined")
	assert.Equal(t, 422, errx.HTTPStatus(e.svc.Join(ctx1, "HERO", "")))
}

// room_unread covers the rooms the session is a member of; a member room it
// never read counts lines, a left room is dropped, the old rooms stay.
func TestService_Unread_MemberRooms(t *testing.T) {
	a, o := idOf("a"), idOf("o")
	e := newMemberEnv(t, fakeSessions{a: open(a, ""), o: open(o, "")}, "HERO", "HERO-1", "HERO-2", "OTHER")
	e.act.session[a] = []model.Hit{
		{Session: a, Room: "HERO", Why: model.WhyHeldTask},
		{Session: a, Room: "HERO-1", Why: model.WhyHeldTask, Holds: true},
		{Session: a, Room: "OTHER", Why: model.WhyWorkedInRepo},
	}
	require.NoError(t, e.store.SetMembership(ctx1, "HERO-2", a, true, e.now)) // joined
	require.NoError(t, e.store.SetMembership(ctx1, "OTHER", a, false, e.now)) // left
	for _, r := range []string{"HERO", "HERO-1", "HERO-2", "OTHER"} {
		_, err := e.svc.Post(ctx1, postAs(r, "news", o))
		require.NoError(t, err)
	}
	got, err := e.svc.Unread(ctx1, a)
	require.NoError(t, err)
	rooms := make([]string, 0, len(got))
	for _, u := range got {
		rooms = append(rooms, u.Room)
	}
	assert.Equal(t, []string{"HERO", "HERO-1", "HERO-2"}, rooms)
}
