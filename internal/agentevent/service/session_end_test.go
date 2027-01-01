package service_test

import (
	"cmp"
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

const process1, process2 = "tok#7-100-5", "tok#7-200-6"

// endings records whose claims were to be freed.
type endings struct {
	got []*taskmodel.EndedHolder
	err error
}

func (e *endings) ReleaseEnded(_ context.Context, h *taskmodel.EndedHolder) error {
	e.got = append(e.got, h)
	return e.err
}

var endedAt = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

// ending is a session of the token tok that ran in these processes.
func ending(t *testing.T, ran ...string) (*service.Service, *endings, *memStore) {
	t.Helper()
	store, out := newMemStore(), &endings{}
	store.sessions["s1"] = &model.Session{SessionID: "s1", TokenID: "tok", MCPCallers: ran}
	svc, err := service.New(service.Config{Storage: store, Tasks: areaTasks{}, Releaser: out, Logger: zap.NewNop(), Clock: func() time.Time { return endedAt }})
	require.NoError(t, err)
	return svc, out, store
}

func end(svc *service.Service, token, reason, process string) error {
	p := hook(model.HookSessionEnd, "", "")
	p["reason"], p["_iamhero"] = reason, map[string]any{"mcp_session": process}
	ctx := actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: token, Type: actor.TypeAgent})
	_, err := svc.Ingest(ctx, &agentevent.IngestInput{Payload: p})
	return err
}

func TestSessionEnd_WhichProcessEnded(t *testing.T) {
	for name, tc := range map[string]struct {
		ran                  []string
		another              bool // an open session runs in that process
		token, process, want string
	}{
		"it exits":                       {ran: []string{process1}, process: "7-100-5", want: process1},
		"the newest of two":              {ran: []string{process1, process2}, process: "7-200-6", want: process2},
		"a late end of an earlier one":   {ran: []string{process1, process2}, process: "7-100-5", want: process1},
		"it has another session":         {ran: []string{process1}, another: true, process: "7-100-5"},
		"the name of another session":    {ran: []string{process1}, process: "7-300-7"},
		"a name nobody knew":             {process: "7-100-5"},
		"no name, one process":           {ran: []string{process1}},
		"no name, two processes":         {ran: []string{process1, process2}},
		"no name, no process":            {},
		"a name without its start":       {ran: []string{process1}, process: "7-100"},
		"another token":                  {ran: []string{process1}, token: "tok2", process: "7-100-5"},
		"another token that has no name": {ran: []string{process1}, token: "tok2"},
	} {
		t.Run(name, func(t *testing.T) {
			svc, out, store := ending(t, tc.ran...)
			store.another = tc.another
			require.NoError(t, end(svc, cmp.Or(tc.token, "tok"), "other", tc.process))
			assert.True(t, store.sessions["s1"].Closed)
			if tc.want == "" {
				assert.Empty(t, out.got)
				return
			}
			assert.Equal(t, []*taskmodel.EndedHolder{{Processes: []string{tc.want}}}, out.got, "nothing by its session id")
		})
	}
}

func TestSessionEnd_WhatFreesNothing(t *testing.T) {
	svc, out, _ := ending(t, process1)
	for _, reason := range []string{"clear", "resume"} {
		require.NoError(t, end(svc, "tok", reason, "7-100-5"))
	}
	ctx := tenant.Set(context.Background(), "u1")
	for _, event := range []string{model.HookStop, model.HookNotification, model.HookSubagentStop, model.HookSessionStart} {
		p := hook(event, "", "")
		p["closed_at"] = endedAt.Format(time.RFC3339Nano)
		ingest(ctx, t, svc, p)
	}
	assert.Empty(t, out.got)
}

// What the runner says of the end of a Codex or Pi session.
func TestSessionEnd_ToldByTheRunner(t *testing.T) {
	for name, tc := range map[string]struct {
		closedAt, checkedAt string
		heard               time.Duration // the hub's last word of the session, from endedAt
		closed              bool          // it was closed already
		want                time.Time     // claims from before it go; zero: none
		stays               bool          // the session stays open
	}{
		"closed":                     {closedAt: "2026-12-15T11:59:50.5Z", checkedAt: "2026-12-15T11:59:58Z", heard: -time.Minute, want: endedAt.Add(-9500 * time.Millisecond)},
		"heard of while it was gone": {closedAt: "2026-12-15T11:59:50Z", checkedAt: "2026-12-15T11:59:58Z", heard: -2 * time.Second, want: endedAt.Add(-10 * time.Second)},
		"heard of since the look":    {closedAt: "2026-12-15T11:59:50Z", checkedAt: "2026-12-15T11:59:58Z", heard: -2*time.Second + time.Millisecond, stays: true},
		"told again":                 {closedAt: "2026-12-15T11:59:50Z", checkedAt: "2026-12-15T11:59:58Z", heard: -time.Second, closed: true, want: endedAt.Add(-10 * time.Second)},
		"a clock that is ahead":      {closedAt: "2026-12-15T13:00:00Z", checkedAt: "2026-12-15T13:00:00Z", heard: -time.Minute, want: endedAt},
		"no proof, or an old runner": {heard: -time.Minute},
		"no time":                    {closedAt: "yesterday", checkedAt: "today", heard: -time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			svc, out, store := ending(t)
			store.sessions["s1"].LastEventAt, store.sessions["s1"].Closed = endedAt.Add(tc.heard), tc.closed
			p := hook(model.HookSessionEnd, "", "")
			if tc.closedAt != "" {
				p["closed_at"], p["checked_at"] = tc.closedAt, tc.checkedAt
			}
			res := ingest(tenant.Set(context.Background(), "u1"), t, svc, p)
			assert.Equal(t, tc.stays, res.Dropped)
			assert.Equal(t, !tc.stays, store.sessions["s1"].Closed)
			if tc.want.IsZero() {
				assert.Empty(t, out.got)
				return
			}
			assert.Equal(t, []*taskmodel.EndedHolder{{SessionID: "s1", At: tc.want}}, out.got)
		})
	}
}

// The relay repeats an end that was answered with an error. What was stored stays.
func TestSessionEnd_AFailureIsToldAgain(t *testing.T) {
	svc, out, store := ending(t, process1)
	out.err = errors.New("no database")
	require.ErrorContains(t, end(svc, "tok", "other", "7-100-5"), "no database")
	require.NotNil(t, store.sessions["s1"].EndedAt)
	require.Len(t, store.events, 1)
	out.err = nil
	require.NoError(t, end(svc, "tok", "other", "7-100-5"))
	assert.Len(t, out.got, 2)
}
