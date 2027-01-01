//go:build integration

package wire

import (
	"context"
	"fmt"
	"strings"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

func taskKey(number int64) string { return fmt.Sprintf("DEMO-%d", number) }

func linkTo(about *taskmodel.Task) string { return taskmodel.LinkKey(hubURL + "/t/" + about.Key) }

func inTenant(person string) any {
	return mock.MatchedBy(func(ctx context.Context) bool { return tenant.Get(ctx) == person })
}

func (r *filingRig) mine() any { return inTenant(tenant.Get(r.ctx)) }

// reads expects the task to be read so many times.
func (r *filingRig) reads(tk *taskmodel.Task, times int) {
	r.store.EXPECT().FindByID(inTenant(tk.TenantID), tk.ID).Return(copyOf(r.t, tk), nil).Times(times)
}

// says is what one read of the comments of the task gives.
func (r *filingRig) says(about *taskmodel.Task, comments ...*taskmodel.Comment) {
	r.said.EXPECT().FindByTaskID(inTenant(about.TenantID), about.ID).Return(comments, nil).Once()
}

// storesComment expects one comment to be written; the result holds it from then on.
func (r *filingRig) storesComment() *taskmodel.Comment {
	got := &taskmodel.Comment{}
	r.said.EXPECT().Create(r.mine(), mock.Anything).RunAndReturn(func(ctx context.Context, c *taskmodel.Comment) error {
		assert.Equal(r.t, tenant.Get(ctx), c.TenantID)
		c.ID, c.CreatedAt = bson.NewObjectID(), utc.Now()
		*got = *copyOf(r.t, c)
		return nil
	}).Once()
	return got
}

// filesNew expects a filing that finds nothing and creates the task of that number.
func (r *filingRig) filesNew(about *taskmodel.Task, number int64) *taskmodel.Task {
	got, asked := &taskmodel.Task{}, &[]string{}
	r.links.EXPECT().FindByFiledPoints(r.mine(), mock.Anything).RunAndReturn(func(_ context.Context, keys []string) ([]*taskmodel.Task, error) {
		*asked = keys
		return nil, nil
	}).Once()
	r.links.EXPECT().FindByLinkKey(r.mine(), linkTo(about), task.MaxTasksByLink).Return(nil, nil).Once()
	r.projects.EXPECT().FindByID(r.mine(), r.project.ID).Return(r.project, nil).Times(2)
	r.store.EXPECT().NextNumber(r.mine(), r.project.ID).Return(number, nil).Once()
	r.store.EXPECT().Create(r.mine(), mock.Anything).RunAndReturn(func(_ context.Context, tk *taskmodel.Task) error {
		assert.Equal(r.t, *asked, tk.FiledPoints, "what was looked for is what it holds")
		*got = *copyOf(r.t, tk)
		return nil
	}).Once()
	return got
}

// finds expects a filing that asks for the points of the collector and gets it.
func (r *filingRig) finds(collector *taskmodel.Task) {
	r.links.EXPECT().FindByFiledPoints(r.mine(), collector.FiledPoints).Return([]*taskmodel.Task{copyOf(r.t, collector)}, nil).Once()
}

// marked expects the key to be recorded on the review, and answers err.
func (r *filingRig) marked(review *taskmodel.Comment, number int64, err error) {
	id := mock.MatchedBy(func(id bson.ObjectID) bool { return id == review.ID }) // known once it is stored
	r.marks.EXPECT().SetReviewFiled(r.mine(), id, taskKey(number), mock.Anything).Return(err).Once()
}

// waiting is what one sweep reads.
func (r *filingRig) waiting(reviews ...*taskmodel.Comment) {
	var out []*taskmodel.Comment
	for _, c := range reviews {
		out = append(out, copyOf(r.t, c))
	}
	r.marks.EXPECT().Unfiled(mock.Anything).Return(out, nil).Once()
}

// filedOnce: the collector is of the reviewed task and has each point whole and once.
func (r *filingRig) filedOnce(collector, about *taskmodel.Task, points []taskmodel.ReviewPoint) {
	r.t.Helper()
	assert.Equal(r.t, about.TenantID, collector.TenantID)
	assert.Len(r.t, collector.FiledPoints, len(points))
	if assert.Len(r.t, collector.Links, 1) {
		assert.Equal(r.t, linkTo(about), collector.Links[0].Key)
	}
	for i := range points {
		for _, text := range []string{points[i].What, points[i].Where, points[i].Fix} {
			if text != "" {
				assert.Equal(r.t, 1, strings.Count(collector.Description, text), text[:min(20, len(text))])
			}
		}
	}
}
