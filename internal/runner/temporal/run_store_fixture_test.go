package temporal

import (
	"context"
	"testing"

	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/mocks"
	"iamhero.dev/internal/runner/model"
)

// servingRun is a run storage that reads this run, as a copy each time. What else a
// test needs it declares; any other call fails the test.
func servingRun(t *testing.T, run *model.Run) *mocks.RunStorage {
	t.Helper()
	s := mocks.NewRunStorage(t)
	s.EXPECT().Get(mock.Anything, mock.Anything, mock.Anything).RunAndReturn(
		func(context.Context, string, bson.ObjectID) (*model.Run, error) {
			cp := *run
			return &cp, nil
		}).Maybe()
	return s
}
