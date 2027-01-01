package delivery_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/mocks"
	"iamhero.dev/internal/delivery/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func verdict(v, sha string) *taskmodel.Comment {
	return &taskmodel.Comment{Review: &taskmodel.Review{Verdict: v, SHA: sha}}
}

func TestElsewhere_OtherTasksAndTheThirdOne(t *testing.T) {
	own, follow, third := bson.NewObjectID(), bson.NewObjectID(), bson.NewObjectID()
	mine, member, head, strange := strings.Repeat("a1", 20), strings.Repeat("b2", 20), strings.Repeat("c3", 20), strings.Repeat("e5", 20)
	rec := &model.Delivery{TaskID: own, Commits: []model.Commit{{Repo: "acme/shop", SHA: mine}}}
	theirs := model.Delivery{TaskID: follow, PRs: []model.PR{{Repo: "acme/shop", HeadSHA: head, Commits: []string{mine, member, head}}}}
	said := []*taskmodel.Comment{
		verdict(taskmodel.ReviewOK, head[:12]), verdict(taskmodel.ReviewOK, strange), verdict(taskmodel.ReviewOK, ""),
		verdict(taskmodel.ReviewBack, member), verdict(taskmodel.ReviewBack, strange),
	}
	records, filed := mocks.NewStorage(t), mocks.NewFiled(t)
	records.EXPECT().HoldingAny(mock.Anything, []string{mine}).Return([]model.Delivery{*rec, theirs}, nil).Once()
	records.EXPECT().HoldingAny(mock.Anything, []string{head, member}).Return([]model.Delivery{theirs, {TaskID: third}}, nil).Once()
	filed.EXPECT().Verdicts(mock.Anything, []bson.ObjectID{follow, third}).Return(said, nil)

	got, err := delivery.Elsewhere(t.Context(), records, filed, own, rec, nil)

	require.NoError(t, err)
	assert.Equal(t, []*taskmodel.Comment{verdict(taskmodel.ReviewOK, head), verdict(taskmodel.ReviewBack, member)}, got.Verdicts)
	assert.Len(t, got.Lines, 2, "the own commit and the pull request that has it")
}
