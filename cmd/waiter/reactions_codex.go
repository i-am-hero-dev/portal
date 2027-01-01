package main

import (
	"context"
	"fmt"
	"time"

	"go.uber.org/zap"

	eventsvc "iamhero.dev/internal/agentevent/service"
	eventstore "iamhero.dev/internal/agentevent/storage"
	agentmsgsvc "iamhero.dev/internal/agentmsg/service"
	agentmsgstore "iamhero.dev/internal/agentmsg/storage"
	tokenstore "iamhero.dev/internal/apitoken/storage"
	"iamhero.dev/internal/reaction"
	reactionwire "iamhero.dev/internal/reaction/wire"
	"iamhero.dev/internal/remerge"
	roomsvc "iamhero.dev/internal/room/service"
	roomstore "iamhero.dev/internal/room/storage"
	runnersvc "iamhero.dev/internal/runner/service"
	taskmodel "iamhero.dev/internal/task/model"
	taskstore "iamhero.dev/internal/task/storage"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/utc"
)

// reviewNote says where a review starts, see automerge.MergeNote.
type reviewNote = func(ctx context.Context, t *taskmodel.Task, repo, sha string) (string, error)

// codexReviews builds the codex reviews: the same sessions list, message queue
// and rooms as the hub's. Storage handles only; the hub owns the indexes.
func codexReviews(ses *mg.Session, d *reactionDeps, store *reaction.Store, effects *reaction.Effects, hosted *runnersvc.CommitReviews, note reviewNote, log *zap.Logger) (*reaction.Codex, error) {
	events := eventstore.NewMongoStorage(ses)
	list, err := eventsvc.NewSessionList(events, nil)
	if err != nil {
		return nil, fmt.Errorf("sessions for reviews: %w", err)
	}
	list.WithProjects(events, log).WithKeys(tokenstore.NewMongoStorage(ses).KeyRights)
	inbox, err := agentmsgsvc.New(agentmsgsvc.Config{
		Storage: agentmsgstore.New(ses), Tasks: taskstore.NewMongoStorage(ses, log), Logger: log.Named("agentmsg"), Sessions: events,
	})
	if err != nil {
		return nil, fmt.Errorf("messages for reviews: %w", err)
	}
	// No members and no notifier: the asked session gets its message anyway.
	rooms, err := roomsvc.New(roomsvc.Config{
		Storage: roomstore.New(ses), Resolver: roomsvc.ProjectTaskResolver{Tasks: d.tasks.Tasks}, Publisher: d.pub, Logger: log,
	})
	if err != nil {
		return nil, fmt.Errorf("rooms for reviews: %w", err)
	}
	return &reaction.Codex{
		Records: store, Effects: effects, Seats: effects.Seats, Room: reactionwire.Room{Rooms: rooms},
		Sessions: &reactionwire.HostedFirst{
			Hosted: hosted, Tasks: d.tasks.Tasks, Note: note, Requests: store,
			Resolved: &remerge.Waiter{Jobs: remerge.NewStore(ses), Every: 500 * time.Millisecond},
			Open:     &reactionwire.CodexSessions{List: list, Messages: inbox, Tasks: d.tasks.Tasks, Comments: d.tasks.Comments, Now: utc.Now},
		},
	}, nil
}
