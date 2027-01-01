package service

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/orchestrator"
	svcmocks "iamhero.dev/internal/orchestrator/service/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Which readers are there is told for every task whose text nobody could read. That a
// kind that is new wakes the orchestrator once is the task domain's and tested there.
func TestReaders_WhoIsThere(t *testing.T) {
	refused := errx.Conflict("no computer of yours is on")
	here, two := []string{"codex-here"}, []string{"codex-other", "codex-here"}
	for name, c := range map[string]struct {
		mayRead               error
		reviewers, able, free []string // able and free are asked only about a Codex
		kinds                 []string
	}{
		"nobody is there":                  {mayRead: refused, kinds: []string{}},
		"a computer can host one":          {kinds: []string{readerHosted}},
		"a free Codex of the project":      {mayRead: refused, reviewers: here, able: here, free: here, kinds: []string{readerOpen}},
		"both":                             {reviewers: here, able: here, free: here, kinds: []string{readerHosted, readerOpen}},
		"one that waits for a usage limit": {mayRead: refused, reviewers: here, kinds: []string{}},
		"one that is busy":                 {mayRead: refused, reviewers: here, able: here, kinds: []string{}},
		"the first cannot, another can":    {mayRead: refused, reviewers: two, able: here, free: here, kinds: []string{readerOpen}},
		"another program is no reader":     {mayRead: refused, reviewers: []string{"claude"}, kinds: []string{}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			r.set.Reviewers = c.reviewers
			if len(c.reviewers) > 0 && c.reviewers[0] != "claude" {
				r.out.EXPECT().AbleReviewers(mock.Anything, r.set.ProjectID, c.reviewers).Return(c.able, nil).Once()
			}
			if len(c.able) > 0 {
				r.events.EXPECT().Free(mock.Anything, c.able, r.now).Return(c.free, nil).Once()
			}
			waits := svcmocks.NewReaderWaits(t)
			waits.EXPECT().NoReader(mock.Anything, r.set.ProjectID).Return([]taskmodel.Task{{ID: bson.NewObjectID()}}, nil)
			waits.EXPECT().SawReaders(mock.Anything, mock.Anything, c.kinds, r.now).Return(nil).Once()
			r.svc.cfg.Readers = &Readers{Waits: waits, MayRead: func(context.Context, *taskmodel.Task) error { return c.mayRead }}
			again := r.svc.textsToRead(context.Background(), &orchestrator.State{Settings: r.set, At: r.now}, r.now)
			assert.Equal(t, r.now.Add(readerLook), again, "it is looked for again")
		})
	}
}

// A failure is no refusal: the look goes on and tries again. With nothing that waits
// for a reader there is nothing to look for.
func TestReaders_FailuresAndNothingToRead(t *testing.T) {
	task := []taskmodel.Task{{ID: bson.NewObjectID()}}
	for name, c := range map[string]struct {
		tasks   []taskmodel.Task
		mayRead error
		again   time.Duration
	}{
		"nothing waits":           {nil, nil, 0},
		"who may read is unknown": {task, errors.New("no database"), readerLook},
	} {
		t.Run(name, func(t *testing.T) {
			r := newHand(t)
			waits := svcmocks.NewReaderWaits(t)
			waits.EXPECT().NoReader(mock.Anything, mock.Anything).Return(c.tasks, nil)
			r.svc.cfg.Readers = &Readers{Waits: waits, MayRead: func(context.Context, *taskmodel.Task) error { return c.mayRead }}
			again := r.svc.textsToRead(context.Background(), &orchestrator.State{Settings: r.set, At: r.now}, r.now)
			if c.again == 0 {
				assert.Zero(t, again)
				return
			}
			assert.Equal(t, r.now.Add(c.again), again)
		})
	}
}
