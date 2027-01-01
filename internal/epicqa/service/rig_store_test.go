package service_test

import (
	"context"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/pkg/tenant"
)

// ofAlice matches the ctx of the epic's tenant.
var ofAlice = mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == "alice" })

// holds says what the store answers from now on: the newest round of the epic, and the
// newest whose result counts. nil: there is none.
func (d *desk) holds(newest, checked *model.Round) { d.newest, d.checked = newest, checked }

func (d *desk) expectLatest() {
	answer := func(r **model.Round) func(context.Context, bson.ObjectID, bool) (*model.Round, error) {
		return func(context.Context, bson.ObjectID, bool) (*model.Round, error) {
			if *r == nil {
				return nil, epicqa.ErrNotFound
			}
			return *r, nil
		}
	}
	d.store.EXPECT().Unsettled(ofAlice, d.epic.ID).RunAndReturn(func(context.Context, bson.ObjectID) ([]model.Filing, error) {
		return d.records, nil
	}).Maybe()
	d.store.EXPECT().Latest(ofAlice, d.epic.ID, false).RunAndReturn(answer(&d.newest)).Maybe()
	d.store.EXPECT().Latest(ofAlice, d.epic.ID, true).RunAndReturn(answer(&d.checked)).Maybe()
}

// reads expects one read of the round by its run.
func (d *desk) reads(r *model.Round) {
	d.store.EXPECT().ByRun(ofAlice, r.RunID).Return(r, nil).Once()
}

// adds expects one new round and returns what was stored. A round that no test expects
// fails the test.
func (d *desk) adds() *model.Round {
	kept := &model.Round{}
	d.store.EXPECT().Add(ofAlice, mock.Anything).Run(func(_ context.Context, r *model.Round) { *kept = *r }).Return(nil).Once()
	return kept
}

// addLosesTo expects one new round, and other was stored before it.
func (d *desk) addLosesTo(other *model.Round) {
	d.store.EXPECT().Add(ofAlice, mock.Anything).Run(func(context.Context, *model.Round) { d.holds(other, nil) }).Return(epicqa.ErrTaken).Once()
}

// ends expects one end of the round and returns what was written. then may change what the
// store holds after it.
func (d *desk) ends(r *model.Round, then func()) *model.End { return d.end(r, true, then) }

// endsTooLate is ends of a round that another one has ended.
func (d *desk) endsTooLate(r *model.Round) *model.End { return d.end(r, false, nil) }

func (d *desk) end(r *model.Round, won bool, then func()) *model.End {
	wrote := &model.End{}
	at := mock.MatchedBy(func(at time.Time) bool { return !at.IsZero() })
	d.store.EXPECT().End(ofAlice, r.ID, mock.Anything, at).Run(func(_ context.Context, _ bson.ObjectID, e *model.End, _ time.Time) {
		*wrote = *e
		if then != nil {
			then()
		}
	}).Return(won, nil).Once()
	return wrote
}
