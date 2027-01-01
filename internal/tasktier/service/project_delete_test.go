package service_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/tasktier/mocks"
	"iamhero.dev/internal/tasktier/service"
)

// A deleted project loses its tier row and its cached repo read; one that
// cannot be removed does not keep the other.
func TestOnProjectDeleted_RemovesBothRows(t *testing.T) {
	id := bson.NewObjectID()
	sets, reads := mocks.NewSets(t), mocks.NewReads(t)
	broken := errors.New("no database")
	sets.EXPECT().DeleteProject(t.Context(), id).Return(broken)
	reads.EXPECT().Delete(t.Context(), id).Return(nil)
	repos := mocks.NewProjectRepos(t)
	svc, err := service.New(service.Config{Sets: sets, Reads: reads, Repos: repos, Logger: zap.NewNop()})
	require.NoError(t, err)
	require.ErrorIs(t, svc.OnProjectDeleted(t.Context(), id), broken)
}
