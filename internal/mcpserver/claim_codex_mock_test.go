package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/agentevent"
	eventmocks "iamhero.dev/internal/agentevent/mocks"
	eventmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver/mocks"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/utc"
)

// codexRig is a hub that knows the sessions "codex-a" and "codex-b" and no other.
func codexRig(t *testing.T) (*rig, *mocks.SessionBinder) {
	t.Helper()
	r := newRig(t)
	r.work.Status = taskmodel.StatusInProgress
	sessions, links := eventmocks.NewSessionList(t), mocks.NewSessionBinder(t)
	sessions.EXPECT().GetSession(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, id string) (*eventmodel.SessionRow, error) {
		if id == "codex-a" || id == "codex-b" {
			return &eventmodel.SessionRow{Session: eventmodel.Session{SessionID: id}}, nil
		}
		return nil, agentevent.ErrSessionNotFound
	}).Maybe()
	r.cfg.Sessions, r.cfg.SessionBinder = sessions, links
	return r, links
}

// Two Codex sessions work on one token and send no session header: the session_id of each
// call makes it a holder of its own, under the id that iamhero knows it by, and it is linked
// to the task.
func TestMCP_CodexSessionsAreHoldersOfTheirOwn(t *testing.T) {
	r, links := codexRig(t)
	holds := func(id, name string) {
		r.tasks.Service.EXPECT().ClaimWaiting(mock.MatchedBy(func(ctx context.Context) bool {
			who := actor.FromContext(ctx, "")
			return who.ID == id && who.Name == name
		}), r.work.ID.Hex(), mock.Anything, "").Return(r.work, nil).Once()
	}
	r.serve()
	claim := func(session string) string {
		return r.must("claim_task", map[string]any{"task_key": "WORK-1", "session_id": session})
	}
	for _, given := range []string{"a", "codex-a"} {
		holds("tok-work#codex-a", "work agent · session codex-a")
		links.EXPECT().BindInterval(mock.Anything, "codex-a", mock.MatchedBy(func(b eventmodel.Binding) bool { return b.TaskID == r.work.ID }), mock.Anything).Return(nil).Once()
		assert.NotContains(t, claim(given), "session_note")
	}

	// An id that nobody reported tells no sessions apart, and the caller is told so, also
	// when the claim is refused.
	r.tasks.Service.EXPECT().ClaimWaiting(mock.Anything, r.work.ID.Hex(), mock.Anything, "").
		Return(nil, task.ErrTaskClaimed.Wrap(errors.New("work agent · session codex-a holds it until 12:00"))).Once()
	text := r.refused("claim_task", map[string]any{"task_key": "WORK-1", "session_id": "zz"})
	assert.Contains(t, text, "session codex-a holds it until")
	assert.Contains(t, text, "iamhero does not know session zz")
	holds("tok-work", "work agent")
	links.EXPECT().BindInterval(mock.Anything, "zz", mock.Anything, mock.Anything).Return(nil).Once()
	assert.Contains(t, claim("zz"), `"session_note":"iamhero does not know session zz`)
}

// release_task names the session only when the claim is held by a session; a claim of the
// key as a whole is given back as the key, whatever session_id comes with the call.
func TestMCP_CodexReleaseIsOfTheHolder(t *testing.T) {
	for holder, want := range map[string]string{"tok-work#codex-a": "tok-work#codex-a", "tok-work": "tok-work"} {
		t.Run(holder, func(t *testing.T) {
			r, _ := codexRig(t)
			ends := mocks.NewSessionReleaser(t)
			r.cfg.SessionReleaser = ends
			r.work.Claim = &taskmodel.Claim{ActorID: holder, ExpiresAt: utc.Now().AddDate(0, 0, 1)}
			r.tasks.Service.EXPECT().Release(mock.MatchedBy(func(ctx context.Context) bool { return actor.FromContext(ctx, "").ID == want }), r.work.ID.Hex()).Return(r.work, nil).Once()
			ends.EXPECT().EndTask(mock.Anything, "codex-a", eventmodel.Binding{TaskID: r.work.ID, TaskKey: "WORK-1"}, mock.Anything).Return(nil).Once()
			r.serve().must("release_task", map[string]any{"task_key": "WORK-1", "session_id": "a"})
		})
	}
}
