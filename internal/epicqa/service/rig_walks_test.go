package service_test

import (
	"context"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/epicqa/model"
)

func (d *desk) expectReady() {
	d.walks.EXPECT().Ready(ofAlice, d.epic.ProjectID).RunAndReturn(func(context.Context, bson.ObjectID) (string, error) { return d.noOne, nil }).Maybe()
}

// queues expects one call that queues the run of a round. why: that run is over.
func (d *desk) queues(why string, err error) {
	d.walks.EXPECT().Walk(ofAlice, mock.Anything).Run(func(_ context.Context, r *model.Round) {
		d.runs, d.briefs = append(d.runs, r.RunID), append(d.briefs, r.Brief())
	}).Return(why, err).Once()
}

// hasRun expects one question whether the round has its run.
func (d *desk) hasRun(r *model.Round, yes bool) {
	same := mock.MatchedBy(func(asked *model.Round) bool { return asked.ID == r.ID })
	d.walks.EXPECT().Queued(ofAlice, same).Return(yes, nil).Once()
}

// loses is a look or a start that finds the run of the walking round over.
func (d *desk) loses(r *model.Round) (*model.Round, *model.End) {
	lost := notRun(r, gone)
	d.hasRun(r, true)
	d.queues(gone, nil)
	return lost, d.ends(r, func() { d.holds(lost, nil) })
}
