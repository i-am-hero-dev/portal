package mcpserver

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// The parent reads like its subtask and does not stop it; the warning of a failed lookup
// stays in the error of a refused tag.
func TestCreateTask_ParentAndTheWarningOfARefusedTag(t *testing.T) {
	id := bson.NewObjectID()
	parent := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-1", Title: "Fix login redirect", ProjectID: id, Status: "todo"}
	made := &taskmodel.Task{ID: bson.NewObjectID(), Key: "DEMO-2", ProjectID: id}
	ctx := tenant.Set(t.Context(), "alice")
	for name, lookup := range map[string]error{"the parent is left out": nil, "the lookup failed": errors.New("away")} {
		t.Run(name, func(t *testing.T) {
			svc := mocks.NewService(t)
			s := &Server{cfg: Config{Tasks: svc, Projects: Listing(t, &projectmodel.Project{ID: id, Key: "DEMO"})}}
			svc.EXPECT().GetByKey(mock.Anything, "DEMO-1").Return(parent, nil)
			svc.EXPECT().WorkingSet(mock.Anything, mock.Anything).Return([]*taskmodel.Task{parent}, lookup)
			svc.EXPECT().Create(mock.Anything, mock.Anything).Return(made, nil).Once()
			svc.EXPECT().SetTag(mock.Anything, made.ID.Hex(), "bad", "").Return(nil, errx.Validation("no such tag")).Once()
			_, _, err := s.createTask(ctx, nil, CreateTaskIn{ProjectKey: "DEMO", Title: parent.Title, ParentKey: "DEMO-1", Tags: []string{"bad"}})
			require.ErrorContains(t, err, "DEMO-2 was created")
			if lookup == nil {
				require.NotContains(t, err.Error(), "Duplicate check")
				return
			}
			require.ErrorContains(t, err, "Duplicate check unavailable")
		})
	}
}
