package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// Who was first is the storage's answer: only that one tells of the session, so a
// choice the owner made since is not taken back by a later hook.
func TestTellOpened_OnlyTheFirst(t *testing.T) {
	for name, c := range map[string]struct {
		first bool
		err   error
		told  int
	}{
		"the first":   {true, nil, 1},
		"a later one": {false, nil, 0},
		"unknown":     {false, errors.New("no database"), 0},
	} {
		t.Run(name, func(t *testing.T) {
			storage := mocks.NewStorage(t)
			storage.EXPECT().MarkOpened(mock.Anything, "new", mock.Anything, mock.Anything).Return(c.first, c.err).Once()
			storage.EXPECT().OpenedDone(mock.Anything, "new").Return(nil).Maybe()
			s := &Service{cfg: Config{Storage: storage, Logger: zap.NewNop()}}
			told := 0
			s.OnOpened(func(context.Context, bson.ObjectID, string) error { told++; return nil })
			s.tellOpened(t.Context(), bson.NewObjectID(), &model.Hook{SessionID: "new", Process: &model.Process{TTY: "ttys001"}}, utc.Now())
			assert.Equal(t, c.told, told)
		})
	}
}

// The tries end only when what is done for a new session went well.
func TestTellOpened_DoneOnlyAfterSuccess(t *testing.T) {
	for name, err := range map[string]error{"went well": nil, "failed": errors.New("not known yet")} {
		t.Run(name, func(t *testing.T) {
			storage := mocks.NewStorage(t)
			storage.EXPECT().MarkOpened(mock.Anything, "new", mock.Anything, mock.Anything).Return(true, nil).Once()
			if err == nil {
				storage.EXPECT().OpenedDone(mock.Anything, "new").Return(nil).Once()
			}
			s := &Service{cfg: Config{Storage: storage, Logger: zap.NewNop()}}
			s.OnOpened(func(context.Context, bson.ObjectID, string) error { return err })
			s.tellOpened(t.Context(), bson.NewObjectID(), &model.Hook{SessionID: "new", Process: &model.Process{TTY: "ttys001"}}, utc.Now())
		})
	}
}

// Only a session in the folder of a project is told of, and only by its first hook.
func TestIngest_ANewSessionOfAProjectIsTold(t *testing.T) {
	project := bson.NewObjectID()
	for name, c := range map[string]struct {
		cwd, lastHook string
		pending       bool
		told          int
	}{
		"in the folder of the project": {cwd: "/demo", told: 1},
		"elsewhere":                    {cwd: "/other"},
		"it told of itself before":     {cwd: "/demo", lastHook: "SessionStart"},
		"the last time failed":         {cwd: "/demo", lastHook: "SessionStart", pending: true, told: 1},
	} {
		t.Run(name, func(t *testing.T) {
			storage, routes := mocks.NewStorage(t), mocks.NewRouteStorage(t)
			a := mock.Anything
			var sess *model.Session
			if c.lastHook != "" {
				sess = &model.Session{SessionID: "new", LastHook: c.lastHook}
				if c.pending {
					sess.OpenPending = &project
				}
			}
			storage.EXPECT().FindSession(a, "new").Return(sess, nil).Maybe()
			storage.EXPECT().ApplySession(a, a).Return(nil).Maybe()
			storage.EXPECT().InsertEvent(a, a).Return(nil)
			storage.EXPECT().MarkOpened(a, "new", a, a).Return(true, nil).Maybe()
			storage.EXPECT().OpenedDone(a, "new").Return(nil).Maybe()
			routes.EXPECT().ListRoutes(a).Return([]model.Route{{ProjectID: project, Kind: model.RouteCwdPrefix, Pattern: "/demo"}}, nil).Maybe()
			s, err := New(Config{Storage: storage, Routes: routes, Tasks: mocks.NewTaskResolver(t), Logger: zap.NewNop()})
			require.NoError(t, err)
			var told []bson.ObjectID
			s.OnOpened(func(_ context.Context, id bson.ObjectID, _ string) error { told = append(told, id); return nil })

			_, err = s.Ingest(tenant.Set(t.Context(), "alice"), &agentevent.IngestInput{Machine: "studio", Payload: map[string]any{
				"session_id": "new", "hook_event_name": "SessionStart", "cwd": c.cwd,
				"_iamhero": map[string]any{"process": map[string]any{"pid": 7.0, "tty": "ttys001"}},
			}})
			require.NoError(t, err)
			require.Len(t, told, c.told)
			if c.told > 0 {
				assert.Equal(t, project, told[0])
			}
		})
	}
}
