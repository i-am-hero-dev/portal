//go:build integration

package storage_test

import (
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/areascope"
)

// The date arrives: one push for the owner, one message for each live session
// that worked on the build task, and nothing more after that.
func TestWake_TheDateArrives(t *testing.T) {
	w := newWorld(t)
	build := w.create(&task.CreateInput{Title: "Import"})
	w.worked(build, "builder", "", true)
	w.worked(build, "closed", "", false)
	w.worked(build, "left", "gone", true)
	w.worked(w.create(&task.CreateInput{Title: "Something else"}), "stranger", "", true)
	check := w.check(build, time.Minute)

	w.pass(30 * time.Second)
	assert.Empty(t, w.phone.got, "not before its time")

	w.pass(30 * time.Second)
	require.Len(t, w.phone.got, 1)
	assert.Equal(t, check.Key+" can go on now", w.phone.got[0].Title)
	assert.Equal(t, "/t/"+check.Key, w.phone.got[0].URL)
	require.Len(t, w.inbox("builder"), 1)
	assert.Contains(t, w.inbox("builder")[0], "Scheduled by iamhero for "+check.Key)
	assert.Contains(t, w.inbox("builder")[0], "It checks "+build.Key)
	for _, id := range []string{"closed", "left", "stranger"} {
		assert.Empty(t, w.inbox(id), id)
	}
	row := w.reminders(check)[0]
	assert.Equal(t, "sent: owner on 1 devices; sessions told 1, gone 2", row.LastStatus)

	// Later changes, a restart of the hub and a repeated timer stay quiet.
	flagged := true
	w.update(check, &task.UpdateInput{Flagged: &flagged})
	require.NoError(t, w.wakes.Reconcile(w.ctx))
	w.pass(48 * time.Hour)
	w.fire(row.ID.Hex())
	assert.Len(t, w.phone.got, 1)
	assert.Len(t, w.inbox("builder"), 1)
}

func TestWake_AMovedDateFiresOnceAtTheNewTime(t *testing.T) {
	for name, broken := range map[string]timers{
		"timer removed":                    {},
		"timer still fires":                {stuck: true},
		"removing it failed once":          {failDelete: 1},
		"removing it fails every time":     {failDelete: 1000},
		"starting the new one failed once": {failUpsert: 1},
		"removing it never answers":        {hangDelete: 1000},
		"removed, but never answers":       {hangDelete: 1000, done: true},
		"starting got no answer once":      {hangUpsert: 1},
		"started, but no answer once":      {hangUpsert: 1, done: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel() // some cases wait a second or two for an answer that never comes
			w := newWorld(t)
			build := w.create(&task.CreateInput{Title: "Import"})
			w.worked(build, "builder", "", true)
			check := w.check(build, time.Minute)
			broken.pending = w.timers.pending
			*w.timers = broken
			later := w.in(4 * time.Minute) // the session counts as live for 5
			w.update(check, &task.UpdateInput{DeferUntil: &later})

			w.pass(2 * time.Minute)
			assert.Empty(t, w.phone.got, "the old date is quiet")
			assert.Empty(t, w.inbox("builder"))
			w.pass(2 * time.Minute)
			assert.Len(t, w.phone.got, 1)
			assert.Len(t, w.inbox("builder"), 1)
		})
	}
}

// A removal without an answer leaves the old row behind. When the date moves
// back to it, its timer is started again.
func TestWake_ADateMovedBackAfterALostAnswerFiresOnce(t *testing.T) {
	w := newWorld(t)
	build := w.create(&task.CreateInput{Title: "Import"})
	w.worked(build, "builder", "", true)
	check := w.check(build, time.Minute)
	first, later := w.in(time.Minute), w.in(4*time.Minute)
	w.timers.hangDelete, w.timers.done = 1000, true
	w.update(check, &task.UpdateInput{DeferUntil: &later})
	w.timers.hangDelete = 0
	w.update(check, &task.UpdateInput{DeferUntil: &first})

	w.pass(time.Minute)
	assert.Len(t, w.phone.got, 1)
	assert.Len(t, w.inbox("builder"), 1)
	w.pass(3 * time.Minute)
	assert.Len(t, w.phone.got, 1)
	assert.Len(t, w.inbox("builder"), 1)
}

// Whatever ends the wait before the date also ends the message.
func TestWake_NothingToWaitFor(t *testing.T) {
	none, why, cancelled, someday := "", "not needed", taskmodel.StatusCancelled, taskmodel.StatusSomeday
	for name, change := range map[string]func(*world, *taskmodel.Task, *taskmodel.Task){
		"closed":       func(w *world, c, _ *taskmodel.Task) { w.update(c, &task.UpdateInput{Status: &cancelled, Reason: &why}) },
		"parked":       func(w *world, c, _ *taskmodel.Task) { w.update(c, &task.UpdateInput{Status: &someday}) },
		"date cleared": func(w *world, c, _ *taskmodel.Task) { w.update(c, &task.UpdateInput{DeferUntil: &none}) },
		"deleted":      func(w *world, c, _ *taskmodel.Task) { require.NoError(w.t, w.tasks.Delete(w.ctx, c.ID.Hex())) },
		"link removed": func(w *world, c, b *taskmodel.Task) {
			_, err := w.tasks.RemoveLink(w.ctx, c.ID.Hex(), b.Key)
			require.NoError(w.t, err)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			build := w.create(&task.CreateInput{Title: "Import"})
			w.worked(build, "builder", "", true)
			check := w.check(build, time.Minute)
			require.Len(t, w.timers.pending, 1)
			change(w, check, build)
			assert.Empty(t, w.reminders(check))
			assert.Empty(t, w.timers.pending)
			w.pass(time.Hour)
			assert.Empty(t, w.phone.got)
			assert.Empty(t, w.inbox("builder"))
		})
	}
}

// The link may come after the date, and only check tasks are announced.
func TestWake_TheLinkMakesTheCheck(t *testing.T) {
	w := newWorld(t)
	build := w.create(&task.CreateInput{Title: "Import"})
	plain := w.create(&task.CreateInput{Title: "Water the plants", DeferUntil: w.in(time.Minute)})
	assert.Empty(t, w.timers.pending)
	_, err := w.tasks.AddLink(w.ctx, plain.ID.Hex(), taskmodel.Link{Kind: taskmodel.LinkChecks, URL: build.Key})
	require.NoError(t, err)
	assert.Len(t, w.timers.pending, 1)
}

// Dates set before the hub knew about wake-ups are planned when it starts.
func TestWake_ReconcileFindsOldChecks(t *testing.T) {
	w := newWorld(t)
	build := w.create(&task.CreateInput{Title: "Import"})
	w.tasks.SetWake(nil)
	check := w.check(build, time.Hour)
	w.create(&task.CreateInput{Title: "Plain", DeferUntil: w.in(time.Hour)})
	require.Empty(t, w.timers.pending)

	require.NoError(t, w.wakes.Reconcile(t.Context()))
	require.NoError(t, w.wakes.Reconcile(t.Context()))
	assert.Len(t, w.timers.pending, 1)
	assert.Len(t, w.reminders(check), 1)
}

// Of several changes at once the stored date wins, also when the caller may
// not see the task any more.
func TestWake_ConcurrentChangesEndAtTheStoredDate(t *testing.T) {
	w := newWorld(t)
	check := w.check(w.create(&task.CreateInput{Title: "Import"}), time.Hour)
	ctx := areascope.With(w.ctx, &areascope.Scope{Areas: []string{"Garage"}})
	var wg sync.WaitGroup
	w.wakes.Scheduler = &locked{next: w.timers}
	for i := range 8 {
		wg.Go(func() {
			at := w.now.Add(time.Duration(i+2) * time.Hour)
			_, err := w.ses.Collection("tasks").UpdateByID(w.ctx, check.ID, bson.D{{Key: "$set", Value: bson.D{{Key: "deferUntil", Value: at}}}})
			assert.NoError(t, err)
			w.wakes.TaskChanged(ctx, check.ID)
		})
	}
	wg.Wait()
	stored, err := w.tasks.GetByID(w.ctx, check.ID.Hex())
	require.NoError(t, err)
	rows := w.reminders(check)
	require.Len(t, rows, 1)
	assert.True(t, rows[0].At.Equal(*stored.DeferUntil))
	assert.Contains(t, w.timers.pending, rows[0].ID.Hex())
}

// A check task of another project goes only to sessions of that project.
func TestWake_StaysInTheProjectOfTheCheck(t *testing.T) {
	w := newWorld(t)
	other := bson.NewObjectID()
	w.addProject(other, "OTHER")
	build := w.create(&task.CreateInput{Title: "Import", ProjectID: other.Hex()})
	w.worked(build, "builder", "", true)
	w.check(build, time.Minute)
	w.pass(time.Minute)
	assert.Len(t, w.phone.got, 1)
	assert.Empty(t, w.inbox("builder"))
}
