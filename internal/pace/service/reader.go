package service

import (
	"context"
	"errors"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/pace"
	"iamhero.dev/internal/pace/model"
)

// Latest is the one read of pace.Store that a request may do.
type Latest interface {
	Latest(ctx context.Context, projectID bson.ObjectID) (*model.Row, error)
}

// Reader gives a request the stored count of a project. It never counts.
type Reader struct{ rows Latest }

// NewReader creates the reader.
func NewReader(rows Latest) *Reader { return &Reader{rows: rows} }

// Newest returns the newest stored count of the project, nil when there is none yet.
// ctx carries the tenant.
func (r *Reader) Newest(ctx context.Context, projectID bson.ObjectID) (*model.Row, error) {
	row, err := r.rows.Latest(ctx, projectID)
	if errors.Is(err, pace.ErrNotCounted) {
		return nil, nil
	}
	return row, err
}
