package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
)

// overlap is a store where somebody writes the overview between the first read
// and the write of the service.
type overlap struct {
	mockStorage
	doc   model.Project
	reads int
}

func (o *overlap) FindByID(context.Context, bson.ObjectID) (*model.Project, error) {
	o.reads++
	p := o.doc
	if o.reads == 1 {
		o.doc.Overview = "agent wrote meanwhile"
	}
	return &p, nil
}

func (o *overlap) Update(_ context.Context, before, after *model.Project) error {
	if before.Overview != after.Overview && before.Overview != o.doc.Overview {
		return project.ErrProjectChanged
	}
	o.doc = *after
	return nil
}

// A write that was decided on an older project is refused; one that stands
// whatever the project holds (an agent's tool call) is repeated on a new read.
func TestUpdate_SomebodyWroteTheSameFieldMeanwhile(t *testing.T) {
	id, text := bson.NewObjectID(), "my text"

	st := &overlap{doc: model.Project{ID: id, Name: "Portal", Overview: "original"}}
	from, err := st.FindByID(context.Background(), id)
	require.NoError(t, err)
	_, err = newTestService(t, st, &mockPublisher{}).Update(tenantCtx("tenant-1"), id.Hex(), &project.UpdateInput{Overview: &text, From: from})
	require.ErrorIs(t, err, project.ErrProjectChanged)
	assert.Equal(t, "agent wrote meanwhile", st.doc.Overview)
	assert.Equal(t, "original", from.Overview, "the caller's project is not changed")

	st = &overlap{doc: model.Project{ID: id, Name: "Portal", Overview: "original"}}
	got, err := newTestService(t, st, &mockPublisher{}).Update(tenantCtx("tenant-1"), id.Hex(), &project.UpdateInput{Overview: &text})
	require.NoError(t, err)
	assert.Equal(t, text, got.Overview)
	assert.Equal(t, 2, st.reads)
}
