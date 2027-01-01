package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/pace"
	"iamhero.dev/internal/pace/model"
)

type stored struct {
	row   *model.Row
	err   error
	asked []bson.ObjectID
}

func (s *stored) Latest(_ context.Context, id bson.ObjectID) (*model.Row, error) {
	s.asked = append(s.asked, id)
	return s.row, s.err
}

func TestReader_Newest(t *testing.T) {
	id, row, down := bson.NewObjectID(), &model.Row{Day: "2026-05-04"}, errors.New("down")
	s := &stored{row: row}
	got, err := NewReader(s).Newest(context.Background(), id)
	require.NoError(t, err)
	assert.Same(t, row, got)
	assert.Equal(t, []bson.ObjectID{id}, s.asked, "one read")

	got, err = NewReader(&stored{err: pace.ErrNotCounted}).Newest(context.Background(), id)
	require.NoError(t, err, "no count yet is no fault")
	assert.Nil(t, got)

	_, err = NewReader(&stored{err: down}).Newest(context.Background(), id)
	assert.ErrorIs(t, err, down)
}
