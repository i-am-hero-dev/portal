//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
)

func TestAdd_TextStoredAndReadBack(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	a, err := s.Add(ctxFor("A"), task, "plan.md", []byte("# Plan"))
	require.NoError(t, err)
	assert.Equal(t, attachment.KindText, a.Kind())
	assert.Equal(t, "MD", a.Label())
	got, err := s.Get(ctxFor("A"), a.ID.Hex())
	require.NoError(t, err)
	data, err := s.Bytes(ctxFor("A"), got)
	require.NoError(t, err)
	assert.Equal(t, "# Plan", string(data))
}
