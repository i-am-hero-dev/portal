package assignnotify

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/actor"
)

func assigned(to string) *taskmodel.Task {
	t := &taskmodel.Task{ID: bson.NewObjectID(), Key: "HERO-7", Title: "Fix the thing"}
	if to != "" {
		t.AssigneeID = &to
	}
	return t
}

func asPerson(id string) context.Context {
	return actor.WithPerson(actor.Set(context.Background(), actor.Actor{ID: id, Type: actor.TypeUser}), id)
}

func asAgent() context.Context {
	return actor.Set(context.Background(), actor.Actor{ID: "tok1", Type: actor.TypeAgent, Name: "planner"})
}

func TestDecide(t *testing.T) {
	cases := []struct {
		name string
		ctx  context.Context
		c    task.Change
		want Kind // "" = silent
	}{
		{"another member assigns it to me", asPerson("bob"), task.Change{Kind: task.ChangeAssignee, To: "alice", Task: assigned("alice")}, KindAssigned},
		{"I assign it to myself", asPerson("alice"), task.Change{Kind: task.ChangeAssignee, To: "alice", Task: assigned("alice")}, ""},
		{"I change the status of my own task", asPerson("alice"), task.Change{Kind: task.ChangeStatus, To: "review", Task: assigned("alice")}, ""},
		{"another member moves my task", asPerson("bob"), task.Change{Kind: task.ChangeStatus, To: "in_progress", Task: assigned("alice")}, KindStatus},
		{"an agent moves my task", asAgent(), task.Change{Kind: task.ChangeStatus, To: "review", Task: assigned("alice")}, KindStatus},
		{"unassigned task: a comment is silent", asPerson("bob"), task.Change{Kind: task.ChangeComment, Task: assigned("")}, ""},
		{"unassigned task: a status move is silent", asPerson("bob"), task.Change{Kind: task.ChangeStatus, To: "done", Task: assigned("")}, ""},
		{"another member comments", asPerson("bob"), task.Change{Kind: task.ChangeComment, Task: assigned("alice")}, KindComment},
		{"an agent comments: too many, silent", asAgent(), task.Change{Kind: task.ChangeComment, Task: assigned("alice")}, ""},
		{"a kind nobody is told about", asPerson("bob"), task.Change{Kind: task.ChangeLink, Task: assigned("alice")}, ""},
		{"no task in the change", asPerson("bob"), task.Change{Kind: task.ChangeStatus}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			n, ok := Decide(tc.ctx, tc.c)
			assert.Equal(t, tc.want != "", ok)
			if ok {
				assert.Equal(t, tc.want, n.Kind)
				assert.Equal(t, "alice", n.AssigneeID)
				assert.Equal(t, "HERO-7", n.TaskKey)
			}
		})
	}
}

// The push names the task and what happened, never the comment text, and
// opens the task page; a key that is not a key falls back to the home page.
func TestPayloadFor(t *testing.T) {
	p := PayloadFor(Notice{Kind: KindStatus, TaskKey: "HERO-7", Title: "Fix the thing", Detail: "in_progress"})
	assert.Equal(t, "HERO-7 is now in progress", p.Title)
	assert.Equal(t, "Fix the thing", p.Body)
	assert.Equal(t, "/t/HERO-7", p.URL)
	assert.Equal(t, "task-HERO-7-status", p.Tag)

	assert.Equal(t, "Assigned to you: HERO-7", PayloadFor(Notice{Kind: KindAssigned, TaskKey: "HERO-7"}).Title)
	assert.Equal(t, "New comment on HERO-7", PayloadFor(Notice{Kind: KindComment, TaskKey: "HERO-7"}).Title)
	assert.Equal(t, "/", PayloadFor(Notice{Kind: KindComment, TaskKey: "../evil"}).URL)
	limit := PayloadFor(Notice{Kind: KindLimit, ProjectID: "../abc", Title: "5.00 of 5.00 USD"})
	assert.Equal(t, "Orchestrator stopped for today", limit.Title)
	assert.Equal(t, "5.00 of 5.00 USD", limit.Body)
	assert.Equal(t, "/projects/..%2Fabc/settings/orchestrator", limit.URL)
	assert.LessOrEqual(t, len([]rune(PayloadFor(Notice{Kind: KindComment, TaskKey: "HERO-7", Title: string(make([]rune, 500))}).Body)), 120)
}
