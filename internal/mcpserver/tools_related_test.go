package mcpserver

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"github.com/stretchr/testify/mock"
	taskmocks "iamhero.dev/internal/task/mocks"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestRelated_LooksUpOnlyTheScoredWords(t *testing.T) {
	q, asked := taskmocks.NewSearchQueries(t), ""
	q.EXPECT().Candidates(mock.Anything, mock.Anything).Run(func(_ context.Context, words string) { asked = words }).Return(nil, nil).Once()
	s := &Server{cfg: Config{SearchQueries: q, Logger: zap.NewNop()}}
	long := &taskmodel.Task{ID: bson.NewObjectID(), Title: "Import worker", Description: strings.Repeat("alpha beta ", 100) + "omega"}
	s.related(context.Background(), long, projectIndex{})
	require.NotEmpty(t, asked)
	assert.Len(t, strings.Fields(asked), 30)
	assert.NotContains(t, asked, "omega")
}
