package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/release"
	releasemocks "iamhero.dev/internal/release/mocks"
	"iamhero.dev/internal/release/model"
	"iamhero.dev/internal/release/service"
	servicemocks "iamhero.dev/internal/release/service/mocks"
	"iamhero.dev/pkg/actor"
	"iamhero.dev/pkg/tenant"
)

// A run never clears the mark of a person, nor one whose author is not known.
func TestClearOfAgent_LeavesThePersonsMarks(t *testing.T) {
	project := bson.NewObjectID()
	for name, by := range map[string]actor.Type{"a person": actor.TypeUser, "nobody knows whose": "", "an agent": actor.TypeAgent} {
		t.Run(name, func(t *testing.T) {
			marks, lines := releasemocks.NewMarks(t), releasemocks.NewLines(t)
			svc, err := service.New(&service.Config{
				Lines: lines, All: releasemocks.NewAllLines(t), Marks: marks, Steps: releasemocks.NewSteps(t), Deliveries: servicemocks.NewDeliveries(t),
				Tasks: servicemocks.NewTasks(t), Verdicts: servicemocks.NewVerdicts(t), Uses: servicemocks.NewRepoUses(t),
				Repos: func(context.Context, bson.ObjectID) ([]string, error) { return nil, nil }, Logger: zap.NewNop(),
			}, "")
			require.NoError(t, err)
			m := &model.Mark{ID: bson.NewObjectID(), ProjectID: project, ByType: by}
			marks.EXPECT().Get(mock.Anything, project, m.ID).Return(m, nil)
			if by == actor.TypeAgent {
				marks.EXPECT().Clear(mock.Anything, project, m.ID, mock.Anything, mock.Anything, false).Return(m, nil).Once()
				lines.EXPECT().Get(mock.Anything, project).Return(nil, release.ErrNotFound).Once()
			}
			_, err = svc.ClearOfAgent(tenant.Set(t.Context(), "alice"), project, m.ID.Hex())
			if by == actor.TypeAgent {
				require.NoError(t, err)
				return
			}
			require.ErrorIs(t, err, release.ErrPersonsMark)
		})
	}
}
