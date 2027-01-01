package service_test

import (
	"context"
	"testing"

	servicemocks "iamhero.dev/internal/task/service/mocks"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	auditmocks "iamhero.dev/internal/audit/mocks"
	eventmocks "iamhero.dev/internal/event/mocks"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task"
	"iamhero.dev/internal/task/mocks"
	"iamhero.dev/internal/task/model"
	"iamhero.dev/internal/task/service"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

type linkStore struct {
	*mocks.Storage
	*servicemocks.CheckStorage
	*servicemocks.LinkConfirmStorage
}

type linkService struct {
	*service.TaskService
	store    linkStore
	projects *projectmocks.Storage
	events   *eventmocks.Publisher
}

func newLinkService(t *testing.T) linkService {
	t.Helper()
	s := linkService{
		store:    linkStore{mocks.NewStorage(t), servicemocks.NewCheckStorage(t), servicemocks.NewLinkConfirmStorage(t)},
		projects: projectmocks.NewStorage(t), events: eventmocks.NewPublisher(t),
	}
	svc, err := service.New(service.Config{Storage: s.store, ProjectStorage: s.projects, Publisher: s.events, AuditService: auditmocks.NewService(t), Logger: zap.NewNop()})
	require.NoError(t, err)
	s.TaskService = svc
	return s
}

func asPerson(id string, kind actor.Type) context.Context {
	return actor.WithPerson(actor.Set(tenant.Set(context.Background(), "u1"), actor.Actor{ID: id, Type: kind, Name: id}), id)
}

// The checks of a merged task move to the target. One that is the target, one the
// target checks and one that checks the target already lose the link instead.
func TestMoveChecks_MovesOrDropsEachLink(t *testing.T) {
	s := newLinkService(t)
	from := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-2"}
	plain := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-3"}
	checked := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-4"}
	both := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-5"}
	to := &model.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Links: []model.Link{{Kind: model.LinkChecks, URL: checked.Key, Key: model.ChecksKey(checked.ID)}}}
	fromKey := model.ChecksKey(from.ID)
	s.store.CheckStorage.EXPECT().FindChecks(mock.Anything, from.ID, mock.Anything).Return([]*model.Task{plain, checked, both, to}, nil).Once()
	link := model.Link{URL: to.Key, Key: model.ChecksKey(to.ID)}
	s.store.CheckStorage.EXPECT().MoveCheck(mock.Anything, plain.ID, fromKey, link, mock.Anything).Return(true, nil).Once()
	s.store.CheckStorage.EXPECT().MoveCheck(mock.Anything, both.ID, fromKey, link, mock.Anything).Return(false, nil).Once()
	for _, gone := range []*model.Task{checked, both, to} {
		s.store.CheckStorage.EXPECT().DropCheck(mock.Anything, gone.ID, fromKey, mock.MatchedBy(func(l model.LinkChange) bool { return l.Removed && l.Label == from.Key })).Return(nil).Once()
	}
	s.store.Storage.EXPECT().FindByID(mock.Anything, mock.Anything).Return(plain, nil).Times(4)
	s.events.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()

	moved, err := s.MoveChecks(asPerson("alice", actor.TypeUser), from, to)
	require.NoError(t, err)
	assert.Equal(t, 1, moved)
}

// A link to a file in another member's vault is confirmed by that member only;
// for anyone else nothing is written.
func TestConfirmLink_AnotherMembersVaultLink(t *testing.T) {
	s := newLinkService(t)
	tk := &model.Task{ID: bson.NewObjectID(), TenantID: "u1", Key: "DEMO-1", Links: []model.Link{{URL: "vault:Notes/a.md", ByPerson: "alice", ByAgent: true}}}
	s.store.Storage.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)

	_, err := s.ConfirmLink(asPerson("bob", actor.TypeUser), tk.ID.Hex(), "vault:Notes/a.md")
	assert.Equal(t, 403, errx.HTTPStatus(err), "got %v", err)

	s.store.LinkConfirmStorage.EXPECT().ConfirmLink(mock.Anything, tk.ID, "vault:Notes/a.md", "alice").Return(nil).Once()
	s.events.EXPECT().Publish(mock.Anything, mock.Anything).Return(nil).Maybe()
	_, err = s.ConfirmLink(asPerson("alice", actor.TypeUser), tk.ID.Hex(), "vault:Notes/a.md")
	require.NoError(t, err)
}

// A move sent with a status or a source that is refused stores nothing: the parent stays.
func TestUpdate_RefusedFieldLeavesParentAlone(t *testing.T) {
	s := newLinkService(t)
	project := &projectmodel.Project{ID: bson.NewObjectID(), Key: "DEMO"}
	old := bson.NewObjectID()
	tk := &model.Task{ID: bson.NewObjectID(), ProjectID: project.ID, Key: "DEMO-3", Status: model.StatusTodo, ParentTaskID: &old}
	s.store.Storage.EXPECT().FindByID(mock.Anything, tk.ID).Return(tk, nil)
	s.projects.EXPECT().FindByID(mock.Anything, project.ID).Return(project, nil)

	parent, status := bson.NewObjectID().Hex(), "no-such-status"
	_, err := s.Update(asPerson("alice", actor.TypeUser), tk.ID.Hex(), &task.UpdateInput{ParentTaskID: &parent, Status: &status})
	require.ErrorIs(t, err, task.ErrInvalidStatus)

	_, err = s.Update(asPerson("alice", actor.TypeUser), tk.ID.Hex(), &task.UpdateInput{ParentTaskID: &parent, Source: &model.Source{URL: "ftp://bad"}})
	assert.Equal(t, 422, errx.HTTPStatus(err), "got %v", err)
}
