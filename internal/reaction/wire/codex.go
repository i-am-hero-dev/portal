package wire

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	msgsvc "iamhero.dev/internal/agentmsg/service"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/internal/room"
	roommodel "iamhero.dev/internal/room/model"
	"iamhero.dev/internal/sessionrelay"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
)

// asker is who the session and the room read as the sender.
const asker = "iamhero"

// Messages queues a message for a session once per id.
type Messages interface {
	SendToSessionOnce(ctx context.Context, id bson.ObjectID, sessionID, text, by string) (*agentmsg.Message, error)
}

// CodexSessions implements reaction.CodexSessions on the sessions list and the
// message queue. Everything is read as the person who handed the task over, so
// no other member's session is asked.
type CodexSessions struct {
	List     agentevent.SessionList
	Messages Messages
	Tasks    interface {
		GetByID(ctx context.Context, id string) (*taskmodel.Task, error)
	}
	Comments interface {
		ListByTask(ctx context.Context, taskID string) ([]*taskmodel.Comment, error)
	}
	Now func() time.Time
}

var _ reaction.CodexSessions = (*CodexSessions)(nil)

// Pick takes the newest of the open Codex sessions that work in the project; one
// that holds no task goes before one that is busy with it. A session that was
// asked already and gave no verdict is asked again only when no other is left.
func (c *CodexSessions) Pick(ctx context.Context, r *reaction.Record) (string, error) {
	rows, err := c.List.ListSessions(actor.WithOwner(ctx, r.OwnerID))
	if err != nil {
		return "", fmt.Errorf("list sessions: %w", err)
	}
	t, err := c.Tasks.GetByID(ctx, r.TaskID.Hex())
	if err != nil {
		return "", fmt.Errorf("load the task: %w", err)
	}
	comments, err := c.Comments.ListByTask(ctx, r.TaskID.Hex())
	if err != nil {
		return "", fmt.Errorf("load the comments: %w", err)
	}
	authors := taskmodel.Authors(t, comments, func(a, b string) bool { return a == b })
	return pick(rows, r, authors, c.Now())
}

func pick(rows []eventmodel.SessionRow, r *reaction.Record, authors []string, now time.Time) (string, error) {
	tried := map[string]int{}
	for i := range r.Attempts {
		tried[r.Attempts[i].Session]++
	}
	var best *eventmodel.SessionRow
	for i := range rows {
		s := &rows[i]
		if !strings.HasPrefix(s.SessionID, sessionrelay.CodexPrefix) || !s.HasLiveChannel(now) || s.NoReview && s.ProjectsKnown {
			continue
		}
		if !s.ProjectsKnown {
			return "", errors.New("the project rules of the sessions could not be read")
		}
		if !eventmodel.InProject(s.Projects, r.ProjectID) || slices.ContainsFunc(authors, s.Holds) {
			continue
		}
		if best == nil || before(s, best, tried) {
			best = s
		}
	}
	if best == nil {
		return "", nil
	}
	return best.SessionID, nil
}

// before reports whether a is the better one to ask.
func before(a, b *eventmodel.SessionRow, tried map[string]int) bool {
	if x, y := tried[a.SessionID], tried[b.SessionID]; x != y {
		return x < y
	}
	if a.Bound() != b.Bound() {
		return !a.Bound()
	}
	return a.LastEventAt.After(b.LastEventAt)
}

// silentFor is how long the asked session's computer may be away before another
// session is asked. A shorter sleep of a laptop is no reason.
const silentFor = time.Hour

// Ask implements reaction.CodexSessions.
func (c *CodexSessions) Ask(ctx context.Context, r *reaction.Record, a *reaction.Attempt, text string) (string, error) {
	ctx = actor.WithOwner(ctx, r.OwnerID)
	m, err := c.Messages.SendToSessionOnce(ctx, a.RunID, a.Session, text, asker)
	var no *errx.Error
	if errors.As(err, &no) && (no.Kind() == errx.KindConflict || no.Kind() == errx.KindNotFound) {
		return "it could not be reached", nil
	}
	if err != nil {
		return "", fmt.Errorf("queue the request: %w", err)
	}
	now := c.Now()
	if msgsvc.DeliveryState(m, now) == "expired" {
		return "it did not take the message", nil
	}
	s, err := c.List.GetSession(ctx, a.Session)
	if errors.Is(err, agentevent.ErrSessionNotFound) {
		return "it is gone", nil
	}
	if err != nil {
		return "", fmt.Errorf("look at the session: %w", err)
	}
	switch {
	case s.Closed:
		return "it was closed before it gave a verdict", nil
	case s.ChannelSeenAt != nil && now.Sub(*s.ChannelSeenAt) > silentFor:
		return "its computer went silent", nil
	}
	return "", nil
}

// Drop implements reaction.CodexSessions: an open session is not interrupted,
// its late verdict changes nothing.
func (*CodexSessions) Drop(context.Context, *reaction.Record, *reaction.Attempt) error { return nil }

// Room implements reaction.TaskRoom.
type Room struct {
	Rooms interface {
		Post(ctx context.Context, in *room.PostInput) (*roommodel.Line, error)
	}
}

var _ reaction.TaskRoom = Room{}

// Request says the line in the task's room.
func (r Room) Request(ctx context.Context, taskKey, text string) error {
	if _, err := r.Rooms.Post(ctx, &room.PostInput{Room: taskKey, Text: text, Kind: string(roommodel.KindRequest), Author: asker}); err != nil {
		return fmt.Errorf("post in the room of %s: %w", taskKey, err)
	}
	return nil
}
