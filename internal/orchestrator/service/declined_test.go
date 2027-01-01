package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
)

// The task storage refuses to end an assignment whose task changed since it was read;
// here is what a look does with that and with a failure.
func TestDecline_WhenToLookAgain(t *testing.T) {
	for name, c := range map[string]struct {
		err   error
		after time.Duration
	}{
		"ended":                      {nil, settle + time.Second},
		"the task changed meanwhile": {orchestrator.ErrTakenMeanwhile, handRetry},
		"an error":                   {errors.New("no database"), handRetry},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t, "one")
			r.declined = []orchestrator.Declined{{TaskID: bson.NewObjectID(), TaskKey: "DEMO-1"}}
			r.decline = func(*orchestrator.Declined) error { return c.err }
			assert.Equal(t, r.now.Add(c.after), r.svc.endDeclined(context.Background(), r.set, r.now))
		})
	}
}

// An error leaves the assignment for the next look, and the others are ended all the same.
func TestDecline_AnErrorHoldsNothingBack(t *testing.T) {
	r := newHand(t, "one")
	r.declined = []orchestrator.Declined{{TaskKey: "DEMO-1"}, {TaskKey: "DEMO-2"}}
	var ended []string
	r.decline = func(d *orchestrator.Declined) error {
		if d.TaskKey == "DEMO-1" {
			return errors.New("no database")
		}
		ended = append(ended, d.TaskKey)
		return nil
	}
	r.sees()
	next := r.look()
	assert.Equal(t, []string{"DEMO-2"}, ended)
	assert.Equal(t, 1, r.went, "the look goes on to what else happened")
	r.soon(next, handRetry)

	r.declinedErr = errors.New("no database")
	assert.Equal(t, r.now.Add(handRetry), r.svc.endDeclined(context.Background(), r.set, r.now))
}
