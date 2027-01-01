package reaction

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	taskmodel "iamhero.dev/internal/task/model"
)

// settled is a store that serves the desk's record and keeps the verdict it is given.
func settled(t *testing.T, d *desk, got **taskmodel.Review) *MockSettler {
	t.Helper()
	s := NewMockSettler(t)
	s.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(d.Get).Maybe()
	s.EXPECT().Settle(mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything, mock.Anything).
		Run(func(_ context.Context, _, _ bson.ObjectID, v *taskmodel.Review, _ int, _ bool, _ time.Time) { *got = v }).Return(true, nil).Maybe()
	return s
}
