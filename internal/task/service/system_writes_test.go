package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/model"
)

const agentText, agentLink = "from the agent", "https://example.com/agent"

// writer is a board with an agent that gets in right before the first write of
// a task that match picks: after the task was read, before it is stored.
type writer struct {
	*board
	pid   string
	match func(*model.Task) bool
	also  func() // what the agent does besides, nil: nothing
	hit   bson.ObjectID
}

func newWriter(t *testing.T) *writer {
	w := &writer{board: newBoard(t)}
	w.pid = w.project(alice).ID.Hex()
	return w
}

func (w *writer) new(parent *model.Task, title string) *model.Task {
	return w.child(as(alice), w.board.svc, w.pid, parent, title)
}

func (w *writer) set(x *model.Task, in *task.UpdateInput) {
	w.t.Helper()
	_, err := w.board.svc.Update(as(alice), x.ID.Hex(), in)
	require.NoError(w.t, err)
}

// watched is the service that the agent writes between the reads and writes of.
func (w *writer) watched() task.Service {
	w.update = func(ctx context.Context, x *model.Task, write func() error) error {
		if w.hit.IsZero() && w.match != nil && w.match(x) {
			w.hit = x.ID
			text := agentText
			w.set(x, &task.UpdateInput{Description: &text})
			require.NoError(w.t, w.store.AddLink(ctx, x.ID, model.Link{URL: agentLink, Kind: "other"}, model.LinkChange{}))
			if w.also != nil {
				w.also()
			}
		}
		return write()
	}
	return w.service()
}

func done() *task.UpdateInput {
	s := model.StatusDone
	return &task.UpdateInput{Status: &s, Checkoff: true}
}

func daily() *task.UpdateInput {
	return &task.UpdateInput{Repeat: &model.RepeatRule{Every: 1, Unit: "day"}}
}

// TestSystemWrites_KeepWhatAnAgentWrote: the system changes tasks as a
// consequence of another change. An agent that writes such a task in the same
// moment keeps its description and its link, and the system's change is made too.
func TestSystemWrites_KeepWhatAnAgentWrote(t *testing.T) {
	// Each case sets up its tasks, says which write the agent gets ahead of,
	// runs the action and returns a check of the system's own change.
	for name, run := range systemWrites() {
		t.Run(name, func(t *testing.T) {
			w := newWriter(t)
			check := run(w)
			require.False(t, w.hit.IsZero(), "the agent never got in")
			got := w.read(w.hit)
			require.Equal(t, agentText, got.Description)
			urls := make([]string, 0, len(got.Links))
			for _, l := range got.Links {
				urls = append(urls, l.URL)
			}
			require.Contains(t, urls, agentLink)
			check(got)
		})
	}
}
