package service_test

import (
	"context"
	"slices"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	deliverymodel "iamhero.dev/internal/delivery/model"
	"iamhero.dev/internal/epicqa/model"
	"iamhero.dev/internal/epicqa/service/mocks"
	"iamhero.dev/internal/ghinstall"
	"iamhero.dev/internal/repofile"
	repomocks "iamhero.dev/internal/repofile/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

func (d *desk) tasksMock() *mocks.EpicTasks {
	m := mocks.NewEpicTasks(d.t)
	m.EXPECT().FindByID(ofAlice, d.epic.ID).RunAndReturn(func(context.Context, bson.ObjectID) (*taskmodel.Task, error) {
		e := *d.epic
		return &e, nil
	}).Maybe()
	m.EXPECT().FindByParentID(ofAlice, d.epic.ID).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Task, error) {
		return d.subs, nil
	}).Maybe()
	return m
}

func (d *desk) commentsMock() *mocks.EpicComments {
	m := mocks.NewEpicComments(d.t)
	m.EXPECT().FindByTaskID(ofAlice, d.epic.ID).RunAndReturn(func(context.Context, bson.ObjectID) ([]*taskmodel.Comment, error) {
		return d.comments, nil
	}).Maybe()
	return m
}

func (d *desk) mergedMock() *mocks.Merged {
	m := mocks.NewMerged(d.t)
	m.EXPECT().ByTasks(ofAlice, mock.Anything).RunAndReturn(func(_ context.Context, ids []bson.ObjectID) ([]deliverymodel.Delivery, error) {
		if err := d.away; err != nil {
			d.away = nil
			return nil, err
		}
		all := append([]deliverymodel.Delivery{{TaskID: d.subs[0].ID, Commits: d.landed}}, d.others...)
		return slices.DeleteFunc(all, func(r deliverymodel.Delivery) bool { return !slices.Contains(ids, r.TaskID) }), nil
	}).Maybe()
	return m
}

func (d *desk) workersMock() *mocks.Workers {
	m := mocks.NewWorkers(d.t)
	m.EXPECT().Worked(ofAlice, mock.Anything).RunAndReturn(func(context.Context, []*taskmodel.Task) ([]string, error) {
		return d.models, d.unknown
	}).Maybe()
	return m
}

func (d *desk) profilesMock() *repomocks.GitHub {
	m := repomocks.NewGitHub(d.t)
	m.EXPECT().ReadAt(ofAlice, mock.Anything, "acme/shop", mock.Anything, model.ProfilePath).RunAndReturn(
		func(_ context.Context, _ *ghinstall.Use, _, _, _ string) (*repofile.Read, error) {
			if d.profile == "" {
				return nil, repofile.Refuse("the repo has no such file at this commit")
			}
			return &repofile.Read{Data: []byte(d.profile)}, nil
		}).Maybe()
	return m
}
