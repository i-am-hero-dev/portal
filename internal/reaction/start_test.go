package reaction

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.temporal.io/sdk/mocks"

	"iamhero.dev/pkg/tenant"
)

// Whoever sees the note knows that a plan comes; the plan carries its number.
func TestStarter_NotesBeforeItStarts(t *testing.T) {
	away := errors.New("the database is away")
	for name, noteErr := range map[string]error{"noted": nil, "the note fails": away} {
		id, flow, notes, started := bson.NewObjectID(), &mocks.Client{}, 0, 0
		flow.On("SignalWithStartWorkflow", mock.Anything, "reaction-plan-"+id.Hex(), planSignal, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
			Run(func(a mock.Arguments) {
				started++
				in, _ := a.Get(3).(PlanInput)
				assert.Equal(t, map[bool]int64{true: 7}[noteErr == nil], in.Asked, name)
				assert.Equal(t, 1, notes, name)
			}).Return(nil, nil)
		s := &Starter{TC: flow, Ask: func(_ context.Context, tenantID string, task bson.ObjectID, input string) (int64, error) {
			notes++
			assert.JSONEq(t, `{"tenantID":"acme","taskID":"`+id.Hex()+`","person":"acme"}`, input)
			assert.Equal(t, "acme "+id.Hex(), tenantID+" "+task.Hex())
			if noteErr != nil {
				return 0, noteErr
			}
			return 7, nil
		}}
		err := s.HandedOver(tenant.Set(t.Context(), "acme"), id)
		require.ErrorIs(t, err, noteErr, name)
		assert.Equal(t, 1, started, name)
	}
}
