package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

var now = time.Date(2026, 12, 30, 15, 0, 0, 0, time.UTC)

// ago is a time some days before the count.
func ago(days float64) time.Time { return now.Add(-time.Duration(days * 24 * float64(time.Hour))) }

// task has the statuses it moved to, each with how many days ago.
func task(kind string, moves ...any) taskmodel.Task {
	t := taskmodel.Task{ID: bson.NewObjectID(), Type: kind}
	from := taskmodel.StatusTodo
	for i := 0; i < len(moves); i += 2 {
		to := moves[i].(string)
		t.StatusHistory = append(t.StatusHistory, taskmodel.StatusChange{From: from, To: to, ChangedAt: ago(moves[i+1].(float64))})
		from = to
	}
	return t
}

// bySubtasks makes the moves with these numbers those of a parent that follows its subtasks.
func bySubtasks(t taskmodel.Task, moves ...int) taskmodel.Task {
	for _, i := range moves {
		c := &t.StatusHistory[i]
		c.ActorType, c.Reason = "system", taskmodel.ReasonAutoRevert
		if c.To == done {
			c.Reason = taskmodel.ReasonAutoComplete
		}
	}
	return t
}

func live(t *taskmodel.Task, at time.Time) deliverymodel.Delivery {
	return deliverymodel.Delivery{TaskID: t.ID, Commits: []deliverymodel.Commit{{SHA: "a", OnDefault: true, ReleasedAt: at}}}
}

const (
	start  = taskmodel.StatusInProgress
	review = taskmodel.StatusReview
	done   = taskmodel.StatusDone
	cancel = taskmodel.StatusCancelled
	docs   = taskmodel.TypeDocs
	bug    = taskmodel.TypeBug
)

func TestCount_OneTask(t *testing.T) {
	type numbers struct{ done, repairs, reopened int }
	for name, c := range map[string]struct {
		task         taskmodel.Task
		this, before numbers
	}{
		"done this week":                    {task: task(docs, start, 2.0, done, 1.0), this: numbers{done: 1}},
		"done at the moment of the count":   {task: task(docs, done, 0.0), this: numbers{done: 1}},
		"done after it":                     {task: task(docs, done, -0.01)},
		"done exactly a week ago":           {task: task(docs, done, 7.0), before: numbers{done: 1}},
		"done just less than a week ago":    {task: task(docs, done, 6.99), this: numbers{done: 1}},
		"done exactly two weeks ago":        {task: task(docs, done, 14.0)},
		"done just less than two weeks ago": {task: task(docs, done, 13.99), before: numbers{done: 1}},
		"cancelled":                         {task: task(docs, start, 2.0, cancel, 1.0)},
		"sent back from review":             {task: task(docs, review, 3.0, start, 2.0, done, 1.0), this: numbers{done: 1}},
		"a bug":                             {task: task(bug, done, 1.0), this: numbers{done: 1, repairs: 1}},
		"a bug that was opened again":       {task: task(bug, done, 3.0, start, 2.0, done, 1.0), this: numbers{1, 1, 1}},
		"opened again three times":          {task: task(docs, done, 6.0, start, 5.0, done, 4.0, start, 3.0, done, 2.0, start, 1.0, done, 0.5), this: numbers{1, 1, 1}},
		"still open again":                  {task: task(docs, done, 3.0, start, 2.0), this: numbers{1, 1, 1}},
		"opened again on hold":              {task: task(docs, done, 3.0, taskmodel.StatusHold, 2.0), this: numbers{1, 1, 1}},
		"done, then cancelled":              {task: task(docs, done, 3.0, cancel, 2.0), this: numbers{done: 1}},
		"done last week and again now":      {task: task(docs, done, 9.0, start, 2.0, done, 1.0), this: numbers{1, 1, 1}},
		"done last week, open since":        {task: task(docs, done, 9.0, start, 2.0), this: numbers{reopened: 1}, before: numbers{done: 1, repairs: 1}},
		"done long ago, opened again now":   {task: task(docs, done, 40.0, start, 2.0), this: numbers{reopened: 1}},
		"opened long ago, done again now":   {task: task(docs, done, 40.0, start, 30.0, done, 1.0), this: numbers{done: 1, repairs: 1}},
		"cancelled after done, then opened": {task: task(docs, done, 40.0, cancel, 5.0, start, 2.0), this: numbers{reopened: 1}},
		"cancelled and opened, never done":  {task: task(docs, cancel, 5.0, start, 2.0, done, 1.0), this: numbers{done: 1}},
		"snoozed after it was done":         {task: task(docs, done, 9.0, done, 1.0), before: numbers{done: 1}},
		"a parent done with its subtasks":   {task: bySubtasks(task(docs, start, 3.0, done, 1.0), 1)},
		"a done parent gets a new subtask":  {task: bySubtasks(task(docs, done, 3.0, start, 2.0, done, 1.0), 1, 2), this: numbers{done: 1}},
		"opened again after the count":      {task: task(docs, done, 1.0, start, -0.01), this: numbers{done: 1}},
	} {
		t.Run(name, func(t *testing.T) {
			row := Count(bson.NewObjectID(), now, []taskmodel.Task{c.task}, nil, nil)
			of := func(w *Week) numbers { return numbers{w.Done, w.Repairs, w.Reopened} }
			assert.Equal(t, c.this, of(&row.This), "this week")
			assert.Equal(t, c.before, of(&row.Before), "the week before")
		})
	}
}

func TestCount_HoursToLive(t *testing.T) {
	auto := task(docs, start, 1.0, done, 1.0)
	auto.StatusHistory[0].Auto = true
	hours := func(h float64) *float64 { return &h }
	for name, c := range map[string]struct {
		task    taskmodel.Task
		liveAt  time.Time
		want    *float64
		notLive int
	}{
		"live after a day":                  {task: task(docs, start, 3.0, done, 1.0), liveAt: ago(2), want: hours(24)},
		"from the first start":              {task: task(docs, start, 4.0, review, 3.5, start, 3.0, done, 1.0), liveAt: ago(2), want: hours(48)},
		"live at the start":                 {task: task(docs, start, 3.0, done, 1.0), liveAt: ago(3), want: hours(0)},
		"live before the start":             {task: task(docs, start, 3.0, done, 1.0), liveAt: ago(4)},
		"never started":                     {task: task(docs, done, 1.0), liveAt: ago(1)},
		"closed in one go":                  {task: auto, liveAt: ago(0.5)},
		"a parent opened by a subtask":      {task: bySubtasks(task(docs, done, 5.0, start, 4.0, done, 1.0), 1), liveAt: ago(2)},
		"not deployed":                      {task: task(docs, start, 3.0, done, 1.0), notLive: 1},
		"deployed after the count":          {task: task(docs, start, 3.0, done, 1.0), liveAt: ago(-0.01), notLive: 1},
		"deployed long after it was closed": {task: task(docs, start, 6.5, done, 6.0), liveAt: ago(0.5), want: hours(144)},
	} {
		t.Run(name, func(t *testing.T) {
			row := Count(bson.NewObjectID(), now, []taskmodel.Task{c.task}, []deliverymodel.Delivery{live(&c.task, c.liveAt)}, nil)
			assert.Equal(t, 1, row.This.Done)
			assert.Equal(t, c.notLive, row.This.NotLive)
			assert.Equal(t, c.want, row.This.MedianHours)
			assert.Equal(t, c.want != nil, row.This.Timed == 1)
		})
	}
	none := task(docs, start, 3.0, done, 1.0)
	assert.Equal(t, 1, Count(bson.NewObjectID(), now, []taskmodel.Task{none}, nil, nil).This.NotLive, "no delivery record")
}

func TestCount_MedianAndEnough(t *testing.T) {
	for _, c := range []struct {
		hours         []float64
		notLive       int
		median        float64
		enough, timed bool
	}{
		{hours: []float64{30, 2, 4}, median: 4},
		{hours: []float64{30, 2, 4, 6}, median: 5},
		{hours: []float64{30, 2, 4, 6}, notLive: 1, median: 5, enough: true},
		{hours: []float64{30, 2, 4, 6, 8}, median: 6, enough: true, timed: true},
	} {
		var tasks []taskmodel.Task
		var records []deliverymodel.Delivery
		for _, h := range c.hours {
			one := task(docs, start, 9.0, done, 8.0)
			tasks, records = append(tasks, one), append(records, live(&one, ago(9).Add(time.Duration(h*float64(time.Hour)))))
		}
		for range c.notLive {
			tasks = append(tasks, task(docs, start, 9.0, done, 8.0))
		}
		row := Count(bson.NewObjectID(), now, tasks, records, nil)
		assert.InDelta(t, c.median, *row.Before.MedianHours, 0.001)
		assert.Equal(t, c.enough, row.Before.Enough)
		assert.Equal(t, c.timed, row.Before.EnoughTimed())
		assert.Equal(t, Week{}, row.This, "the other week has none of it")
	}
}

func TestCount_TakenBack(t *testing.T) {
	rollbacks := []time.Time{ago(-0.01), ago(0), ago(6.99), ago(7), ago(14)}
	row := Count(bson.NewObjectID(), now, []taskmodel.Task{task(docs, done, 3.0, start, 2.0)}, nil, rollbacks)
	assert.Equal(t, 2, row.This.Rollbacks)
	assert.Equal(t, 1, row.Before.Rollbacks)
	assert.Equal(t, 3, row.This.TakenBack(), "a rollback and a task that was opened again are two")
}

func TestCount_TheDayIsOfUTC(t *testing.T) {
	project := bson.NewObjectID()
	at := time.Date(2026, 12, 31, 1, 0, 0, 0, time.FixedZone("ahead", 2*60*60))
	row := Count(project, at, nil, nil, nil)
	assert.Equal(t, &Row{ProjectID: project, Day: "2026-12-30", CountedAt: at, Begun: at.UnixNano()}, row, "a quiet project has a row of zeros")
}
