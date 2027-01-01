package apps

import (
	"context"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	roomactivity "iamhero.dev/internal/room/activity"
	roomsvc "iamhero.dev/internal/room/service"
	roomstore "iamhero.dev/internal/room/storage"
	"iamhero.dev/pkg/mg"
)

// newRoomStore opens the room log storage and its indexes. It returns nil
// (room tools not offered) when the indexes cannot be made.
func newRoomStore(mongo *mg.Session, log *zap.Logger) *roomstore.Mongo {
	store := roomstore.New(mongo)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.EnsureIndexes(ctx); err != nil {
		log.Error("rooms disabled", zap.Error(err))
		return nil
	}
	return store
}

// roomService builds the room log on the stored lines. A room exists while
// its project or task is visible to the caller, which the task and project
// services decide the same way get_task and list_projects do.
func roomService(d *routeDeps, log *zap.Logger) mcpserver.Rooms {
	if d.agentSessions == nil || d.agentSessions.rooms == nil {
		return nil // a typed nil would make the interface non-nil
	}
	cfg := roomsvc.Config{
		Storage:   d.agentSessions.rooms,
		Resolver:  roomsvc.ProjectTaskResolver{Tasks: d.taskSvc, Projects: d.projSvc},
		Publisher: d.publisher,
		Logger:    log,
	}
	// Membership and notifications need the session data and the inbox; a
	// hub without them still has working rooms, with no members.
	if d.agentSessions.store != nil && d.agentSessions.list != nil && d.agentInbox != nil {
		cfg.Activity = &roomactivity.Activity{Events: d.agentSessions.store, Tasks: d.taskSvc, Projects: d.projSvc}
		cfg.Sessions = roomactivity.Sessions{List: d.agentSessions.list, Store: d.agentSessions.store}
		cfg.Notifier = d.agentInbox
	}
	svc, err := roomsvc.New(cfg)
	if err != nil {
		log.Error("rooms disabled", zap.Error(err))
		return nil
	}
	return svc
}
