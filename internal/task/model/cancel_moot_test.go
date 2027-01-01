package model

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
)

func TestCancelMoot(t *testing.T) {
	at := time.Date(2026, 1, 2, 3, 0, 0, 500_300_000, time.UTC)
	ms, early := time.Millisecond, at.Add(-time.Hour)
	asked := func(id string, when time.Time) Question { return Question{ID: id, AskedAt: when} }
	found := func(n int) []StatusChange { return []StatusChange{{To: StatusCancelled, ChangedAt: at, Questions: &n}} }
	cancelled := []StatusChange{{To: StatusCancelled, ChangedAt: at}} // from before the questions were counted
	one, two := 0, 1
	counted := []StatusChange{{To: StatusCancelled, ChangedAt: at, Questions: &one}, {From: StatusCancelled, To: StatusTodo, ChangedAt: at}, {To: StatusCancelled, ChangedAt: at, Questions: &two}}
	again := []StatusChange{{To: StatusCancelled, ChangedAt: at}, {From: StatusCancelled, To: StatusTodo, ChangedAt: at.Add(time.Minute)}, {To: StatusCancelled, ChangedAt: at.Add(time.Hour)}}
	answered, commits, offer, publish := asked("Q1", early), asked("Q1", early), asked("Q1", early), asked("Q1", early)
	answered.AnsweredAt, commits.Commits, offer.Ref = &at, []string{"a1b2c3d4"}, SplitRefPrefix+"g1"
	publish.Publish = &Publish{Repo: "acme/lib"}
	triaged, returned := asked("Q1", early), asked("Q1", early)
	triaged.Triage, returned.Triage = &QuestionTriage{State: TriagePending}, &QuestionTriage{State: TriageReturned}
	for name, tc := range map[string]struct {
		status  string
		history []StatusChange
		q       Question
		want    bool
	}{
		"asked before":                      {StatusCancelled, cancelled, asked("Q1", at.Add(-time.Hour)), true},
		"there at the cancel":               {StatusCancelled, found(1), asked("Q1", at.Truncate(ms)), true},
		"not there, the same millisecond":   {StatusCancelled, found(0), asked("Q1", at.Truncate(ms)), false},
		"the number counts, not the clock":  {StatusCancelled, found(0), asked("Q1", at.Add(-time.Hour)), false},
		"a snooze is no cancel":             {StatusCancelled, append(found(0), StatusChange{From: StatusCancelled, To: StatusCancelled, ChangedAt: at.Add(time.Hour)}), asked("Q1", at), false},
		"there at the second of two":        {StatusCancelled, counted, asked("Q1", at), true},
		"not counted, the same millisecond": {StatusCancelled, cancelled, asked("Q1", at.Truncate(ms)), false},
		"asked a millisecond after":         {StatusCancelled, cancelled, asked("Q1", at.Add(ms)), false},
		"asked after the first of two":      {StatusCancelled, again, asked("Q1", at.Add(ms)), true},
		"asked after the second":            {StatusCancelled, again, asked("Q1", at.Add(2*time.Hour)), false},
		"cancelled once, open again":        {StatusTodo, again[:2], asked("Q1", at.Add(-time.Hour)), false},
		"done":                              {StatusDone, []StatusChange{{To: StatusDone, ChangedAt: at}}, asked("Q1", at), false},
		"someday":                           {StatusSomeday, []StatusChange{{To: StatusSomeday, ChangedAt: at}}, asked("Q1", at), false},
		"nobody knows when it was":          {StatusCancelled, nil, asked("Q1", at), false},
		"answered":                          {StatusCancelled, cancelled, answered, false},
		"it asks to approve commits":        {StatusCancelled, cancelled, commits, false},
		"it asks to publish":                {StatusCancelled, cancelled, publish, true},
		"it is being sorted":                {StatusCancelled, cancelled, triaged, false},
		"it went back to the asker":         {StatusCancelled, cancelled, returned, false},
		"the split offer":                   {StatusCancelled, cancelled, offer, true},
	} {
		t.Run(name, func(t *testing.T) {
			var want []string
			if tc.want {
				want = []string{"Q1"}
			}
			assert.Equal(t, want, (&Task{Status: tc.status, StatusHistory: tc.history, Questions: []Question{tc.q}}).CancelMoot())
		})
	}
}
