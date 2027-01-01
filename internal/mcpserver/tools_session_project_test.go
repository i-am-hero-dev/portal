package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/pkg/utc"
)

func TestListSessions_OnlyOfTheProject(t *testing.T) {
	r := newProjectRig(t)
	_, out, err := mcpserver.ListSessions(r.s, context.Background(), nil, mcpserver.ListSessionsIn{ProjectKey: "demo"})
	require.NoError(t, err)
	require.Len(t, out.Sessions, 2)
	assert.Equal(t, "d1", out.Sessions[0].SessionID)
	assert.Equal(t, []string{"DEMO"}, out.Sessions[0].Projects)
	assert.Equal(t, "d2", out.Sessions[1].SessionID)

	_, _, err = mcpserver.ListSessions(r.s, context.Background(), nil, mcpserver.ListSessionsIn{ProjectKey: "NOPE"})
	require.ErrorContains(t, err, "project not found")
}

func TestTaskMessage_StaysInTheTasksProject(t *testing.T) {
	ctx := context.Background()
	at := utc.Now().AddDate(0, 0, 1).Format("2006-01-02T15:04:05Z07:00")
	ways := map[string]func(r *projectRig, sid string) error{
		"send with task_key": func(r *projectRig, sid string) error {
			_, _, err := mcpserver.SendSessionMessage(r.s, ctx, nil, mcpserver.SendSessionMessageIn{SessionID: sid, TaskKey: "DEMO-1", Text: "look"})
			return err
		},
		"send with project_key": func(r *projectRig, sid string) error {
			_, _, err := mcpserver.SendSessionMessage(r.s, ctx, nil, mcpserver.SendSessionMessageIn{SessionID: sid, ProjectKey: "demo", Text: "look"})
			return err
		},
		"send with the key in the text": func(r *projectRig, sid string) error {
			_, _, err := mcpserver.SendSessionMessage(r.s, ctx, nil, mcpserver.SendSessionMessageIn{SessionID: sid, Text: "DEMO-1 is yours"})
			return err
		},
		"assign": func(r *projectRig, sid string) error {
			_, _, err := mcpserver.AssignTask(r.s, ctx, nil, mcpserver.AssignTaskIn{SessionID: sid, TaskKey: "DEMO-1", Text: "yours"})
			return err
		},
		"schedule": func(r *projectRig, sid string) error {
			_, _, err := mcpserver.ScheduleSessionMessage(r.s, ctx, nil, mcpserver.ScheduleSessionMessageIn{SessionID: sid, TaskKey: "DEMO-1", Text: "run", At: at})
			return err
		},
	}
	for name, send := range ways {
		t.Run(name, func(t *testing.T) {
			r := newProjectRig(t)
			for _, sid := range []string{"f1", "f2", "f3", "none"} {
				err := send(r, sid)
				require.Error(t, err, sid)
				assert.Contains(t, err.Error(), "nothing was sent")
				assert.Contains(t, err.Error(), `d1 "codex d1" on laptop`, "the refusal names the sessions that fit")
				assert.NotContains(t, err.Error(), `"codex f`)
			}
			assert.Empty(t, r.msgs.to)
			assert.Zero(t, r.assigned, "a refused hand-out records nothing")
			assert.Empty(t, r.sched.created)

			require.NoError(t, send(r, "d2"))
			assert.Equal(t, 1, len(r.msgs.to)+len(r.sched.created))
			for _, c := range r.sched.created {
				assert.True(t, c.ProjectOnly, "checked again when it is sent")
			}
		})
	}
}

func TestPlainMessage_DoesNotCrossProjects(t *testing.T) {
	r := newProjectRig(t)
	send := func(from, to, text string) error {
		_, _, err := mcpserver.SendSessionMessage(r.s, context.Background(), nil, mcpserver.SendSessionMessageIn{SessionID: to, FromSessionID: from, Text: text})
		return err
	}
	require.NoError(t, send("d1", "d2", "are you free?"))
	require.NoError(t, send("d1", "none", "are you free?"), "a session of no project is not of another one")
	require.NoError(t, send("none", "f1", "are you free?"))
	require.NoError(t, send("", "f1", "are you free?"))
	require.NoError(t, send("", "f1", "FILM-3 is next"))
	err := send("d1", "f1", "are you free?")
	require.ErrorContains(t, err, "works in FILM, not in DEMO")
	require.Error(t, send("d1", "f1", "FILM-3 is next"), "naming the receiver's task does not open the way")
	require.Error(t, send("", "f1", "FILM-3, like DEMO-1"), "the text names a task of a foreign project")
	assert.Len(t, r.msgs.to, 5)
}

// task_key says what the message is about; it does not hide who sends it.
func TestTaskMessage_TheSenderIsCheckedToo(t *testing.T) {
	ctx := context.Background()
	r := newProjectRig(t)
	send := func(from, to, text string) error {
		_, _, err := mcpserver.SendSessionMessage(r.s, ctx, nil, mcpserver.SendSessionMessageIn{SessionID: to, FromSessionID: from, TaskKey: "DEMO-1", Text: text})
		return err
	}
	require.ErrorContains(t, send("f1", "d1", "look"), "works in DEMO, not in FILM")
	_, _, err := mcpserver.AssignTask(r.s, ctx, nil, mcpserver.AssignTaskIn{SessionID: "d1", FromSessionID: "f1", TaskKey: "DEMO-1", Text: "yours"})
	require.ErrorContains(t, err, "works in DEMO, not in FILM")
	assert.Empty(t, r.msgs.to)
	assert.Zero(t, r.assigned)
	require.NoError(t, send("d1", "d2", "do it after FILM-3"), "another project's task may be mentioned")
}

// A session that holds a task works for its project, wherever it sits.
func TestPlainMessage_ReachesTheHolderOfAnOwnTask(t *testing.T) {
	r := newProjectRig(t)
	r.rows[2].TaskKey = "DEMO-1" // f1
	send := func(from, to, text string) error {
		_, _, err := mcpserver.SendSessionMessage(r.s, context.Background(), nil, mcpserver.SendSessionMessageIn{SessionID: to, FromSessionID: from, Text: text})
		return err
	}
	require.NoError(t, send("d1", "f1", "any news on DEMO-1?"))
	require.NoError(t, send("f1", "d1", "DEMO-1 is ready"))
	require.Error(t, send("d1", "f1", "DEMO-2 is next"), "only the task it holds")
	require.Error(t, send("d1", "f2", "any news?"))
	r.rows[5].TaskKey, r.rows[5].Projects = "DEMO-2", []model.ProjectRef{{ID: bson.NewObjectID(), Key: "GAME"}}
	require.NoError(t, send("f1", "none", "are you done?"), "both work for DEMO")
}

func TestProjectCheck_RefusesWhenItCannotBeMade(t *testing.T) {
	r := newProjectRig(t)
	in := mcpserver.SendSessionMessageIn{SessionID: "d1", TaskKey: "DEMO-1", Text: "x"}
	for i := range r.rows {
		r.rows[i].Projects, r.rows[i].ProjectsKnown = nil, false
	}
	_, _, err := mcpserver.SendSessionMessage(r.s, context.Background(), nil, in)
	require.ErrorIs(t, err, mcpserver.ErrProjectsUnread)
	r.cfg.Sessions = mcpserver.UnreadableSessions(t, errors.New("db down"))
	r.s = mcpserver.Bare(&r.cfg)
	_, _, err = mcpserver.SendSessionMessage(r.s, context.Background(), nil, in)
	require.ErrorContains(t, err, "db down")
	assert.Empty(t, r.msgs.to)
}
