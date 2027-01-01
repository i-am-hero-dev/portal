//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
)

func TestProject_AddListCountAndTenantIsolation(t *testing.T) {
	s := newSvc(t)
	proj, task := bson.NewObjectID(), bson.NewObjectID()
	a, err := s.AddToProject(ctxFor("A"), proj, "meeting.md", []byte("# Meeting"))
	require.NoError(t, err)
	assert.Equal(t, proj, a.ProjectID)
	assert.True(t, a.TaskID.IsZero(), "a project file has no task")

	_, err = s.Add(ctxFor("A"), task, "task.md", []byte("# Task"))
	require.NoError(t, err)

	list, err := s.ListForProject(ctxFor("A"), proj)
	require.NoError(t, err)
	require.Len(t, list, 1, "task files are not project files")
	assert.Nil(t, list[0].Data)
	n, err := s.CountForProject(ctxFor("A"), proj)
	require.NoError(t, err)
	assert.Equal(t, 1, n)

	other, err := s.ListForProject(ctxFor("B"), proj)
	require.NoError(t, err)
	assert.Empty(t, other, "another tenant sees nothing")
	_, err = s.Get(ctxFor("B"), a.ID.Hex())
	require.ErrorIs(t, err, attachment.ErrNotFound)
}

func TestProject_LimitPerProject(t *testing.T) {
	s := newSvc(t)
	proj := bson.NewObjectID()
	for range attachment.MaxPerTask {
		_, err := s.AddToProject(ctxFor("A"), proj, "n.txt", []byte("x"))
		require.NoError(t, err)
	}
	_, err := s.AddToProject(ctxFor("A"), proj, "n.txt", []byte("x"))
	require.ErrorIs(t, err, attachment.ErrTooMany)
	_, err = s.AddToProject(ctxFor("A"), bson.NewObjectID(), "n.txt", []byte("x"))
	require.NoError(t, err, "the limit is per project")
}

func TestProjectUploadLink_AttachesToProject(t *testing.T) {
	s := newSvc(t)
	proj := bson.NewObjectID()
	token, _, err := s.NewProjectUploadLink(ctxFor("A"), proj)
	require.NoError(t, err)
	a, err := s.AddWithLink(context.Background(), token, "notes.md", []byte("# n"))
	require.NoError(t, err)
	assert.Equal(t, proj, a.ProjectID)
	assert.True(t, a.TaskID.IsZero())
	assert.Equal(t, "A", a.TenantID)
}
