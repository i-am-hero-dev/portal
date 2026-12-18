package apps

import (
	"context"
	"time"

	"github.com/gofiber/fiber/v3"
	"go.uber.org/zap"

	"iamhero.dev/internal/room"
	taskview "iamhero.dev/internal/task/handlers/view"
	tasksvc "iamhero.dev/internal/task/service"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
)

// newTabSeenStore opens the store of when the owner last opened each tab of
// a task page. Nil (no badges, the tabs still work) when its index cannot
// be made.
func newTabSeenStore(mongo *mg.Session, log *zap.Logger) *taskstore.TabSeenMongoStorage {
	store := taskstore.NewTabSeenMongoStorage(mongo)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if err := store.EnsureIndexes(ctx); err != nil {
		log.Error("task tab badges disabled", zap.Error(err))
		return nil
	}
	return store
}

// roomNewLines counts, for the room badge of the task page, the lines of a
// room written by others than the owner after a time. It reads the newest
// room.MaxLimit lines, which is more than a badge needs to say "99+".
type roomNewLines struct{ rooms room.Service }

func (r roomNewLines) NewLines(ctx context.Context, name string, since time.Time) (int, error) {
	lines, err := r.rooms.Read(ctx, &room.ReadInput{Room: name, Limit: room.MaxLimit})
	if err != nil {
		return 0, err
	}
	n := 0
	for i := range lines {
		if !lines[i].FromOwner && lines[i].CreatedAt.After(since) {
			n++
		}
	}
	return n, nil
}

// registerTabNav serves the room tab and the badge nav of the task page.
// The routes are always there: the room tab is the only way to the task's
// room, so a seen store that failed to start only drops the counts.
func registerTabNav(protected fiber.Router, d *routeDeps, rooms room.Service, log *zap.Logger) {
	taskview.NewTabNavHandler(d.taskSvc, tabBadges(d, rooms, log)).RegisterRoutes(protected)
}

// tabBadges is the badge counter, or nil (no counts) without the seen store.
// A nil *TabBadges is never returned inside the interface.
func tabBadges(d *routeDeps, rooms room.Service, log *zap.Logger) taskview.TabBadges {
	if d.tabSeen == nil {
		return nil
	}
	var counter tasksvc.RoomCounter
	if rooms != nil {
		counter = roomNewLines{rooms: rooms}
	}
	badges, err := tasksvc.NewTabBadges(d.tabSeen, d.commentSvc, counter)
	if err != nil {
		log.Error("task tab badges disabled", zap.Error(err))
		return nil
	}
	return badges
}
