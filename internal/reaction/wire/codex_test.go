package wire

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentmsg"
	"iamhero.dev/internal/reaction"
	"iamhero.dev/pkg/errx"
)

var noon = time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)

func row(id string, project bson.ObjectID, active time.Duration) eventmodel.SessionRow {
	seen := noon.Add(-time.Second)
	return eventmodel.SessionRow{
		Session:  eventmodel.Session{SessionID: id, ChannelSeenAt: &seen, LastEventAt: noon.Add(-active)},
		Projects: []eventmodel.ProjectRef{{ID: project}}, ProjectsKnown: true,
	}
}

func TestPick(t *testing.T) {
	shop, other, task := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	busy, closed, silent, unread := row("codex-busy", shop, 0), row("codex-closed", shop, 0), row("codex-silent", shop, time.Hour), row("codex-unread", shop, 0)
	busy.TaskID, closed.Closed, silent.ChannelSeenAt, unread.ProjectsKnown = &task, true, nil, false
	older, newer := row("codex-older", shop, time.Hour), row("codex-newer", shop, time.Minute)
	asked := func(tried ...string) *reaction.Record {
		r := &reaction.Record{ProjectID: shop}
		for _, s := range tried {
			r.Attempts = append(r.Attempts, reaction.Attempt{Session: s, Problem: "it did not take the message"})
		}
		return r
	}
	for name, c := range map[string]struct {
		rows    []eventmodel.SessionRow
		authors []string
		tried   []string
		want    string
	}{
		"nobody":                         {},
		"the newest":                     {rows: []eventmodel.SessionRow{older, newer}, want: "codex-newer"},
		"a free one before a busy one":   {rows: []eventmodel.SessionRow{busy, older}, want: "codex-older"},
		"a busy one before none":         {rows: []eventmodel.SessionRow{busy}, want: "codex-busy"},
		"never the author":               {rows: []eventmodel.SessionRow{older, newer}, authors: []string{"tok#codex-newer"}, want: "codex-older"},
		"another one than the last":      {rows: []eventmodel.SessionRow{older, newer}, tried: []string{"codex-newer"}, want: "codex-older"},
		"again when no other is left":    {rows: []eventmodel.SessionRow{newer}, tried: []string{"codex-newer"}, want: "codex-newer"},
		"no other project":               {rows: []eventmodel.SessionRow{row("codex-far", other, 0)}},
		"not a Claude session":           {rows: []eventmodel.SessionRow{row("7f3a", shop, 0)}},
		"neither closed nor unreachable": {rows: []eventmodel.SessionRow{closed, silent}},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := pick(c.rows, asked(c.tried...), c.authors, noon)
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
	_, err := pick([]eventmodel.SessionRow{unread}, asked(), nil, noon)
	require.Error(t, err, "not knowing the project is not the same as no session")
}

type queue struct {
	agentevent.SessionList
	m   *agentmsg.Message
	err error
	s   *eventmodel.SessionRow
}

func (q queue) SendToSessionOnce(context.Context, bson.ObjectID, string, string, string) (*agentmsg.Message, error) {
	return q.m, q.err
}

func (q queue) GetSession(context.Context, string) (*eventmodel.SessionRow, error) {
	if q.s == nil {
		return nil, agentevent.ErrSessionNotFound
	}
	return q.s, nil
}

func TestAsk_SaysWhyASessionWillNotAnswer(t *testing.T) {
	open, closed, away := row("codex-a", bson.NewObjectID(), 0), row("codex-a", bson.NewObjectID(), 0), row("codex-a", bson.NewObjectID(), 0)
	closed.Closed = true
	long := noon.Add(-2 * time.Hour)
	away.ChannelSeenAt = &long
	fresh, old := &agentmsg.Message{CreatedAt: noon}, &agentmsg.Message{CreatedAt: noon.Add(-2 * time.Hour)}
	read := &agentmsg.Message{CreatedAt: old.CreatedAt, SeenAt: &long}
	for name, c := range map[string]struct {
		q    queue
		want string
	}{
		"queued":              {queue{m: fresh, s: &open}, ""},
		"read, still at work": {queue{m: read, s: &open}, ""},
		"never taken":         {queue{m: old, s: &open}, "it did not take the message"},
		"closed":              {queue{m: read, s: &closed}, "it was closed before it gave a verdict"},
		"away":                {queue{m: read, s: &away}, "its computer went silent"},
		"refused":             {queue{err: errx.Conflict("no channel")}, "it could not be reached"},
		"gone":                {queue{m: read}, "it is gone"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &CodexSessions{List: c.q, Messages: c.q, Now: func() time.Time { return noon }}
			got, err := s.Ask(t.Context(), &reaction.Record{}, &reaction.Attempt{Session: "codex-a"}, "read it")
			require.NoError(t, err)
			assert.Equal(t, c.want, got)
		})
	}
	s := &CodexSessions{Messages: queue{err: errors.New("the database is away")}, Now: func() time.Time { return noon }}
	_, err := s.Ask(t.Context(), &reaction.Record{}, &reaction.Attempt{}, "read it")
	require.Error(t, err)
}
