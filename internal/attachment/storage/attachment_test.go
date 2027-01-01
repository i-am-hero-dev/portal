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

func TestAdd_SniffsTypeAndIsolatesTenants(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	a, err := s.Add(ctxFor("A"), task, "../../etc/shot.png", pngBytes(t))
	require.NoError(t, err)
	assert.Equal(t, "image/png", a.ContentType)
	assert.Equal(t, "shot.png", a.Name, "path parts stripped")
	assert.Equal(t, "bot", a.Author)

	_, err = s.Add(ctxFor("A"), task, "x.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`))
	require.ErrorIs(t, err, attachment.ErrType, "svg refused")
	_, err = s.Add(ctxFor("A"), task, "x.png", []byte("<html><script>alert(1)</script>"))
	require.ErrorIs(t, err, attachment.ErrType, "the name does not decide the type")
	_, err = s.Add(ctxFor("A"), task, "big.png", make([]byte, attachment.MaxSize+1))
	require.ErrorIs(t, err, attachment.ErrTooBig)

	_, err = s.Get(ctxFor("B"), a.ID.Hex())
	require.ErrorIs(t, err, attachment.ErrNotFound, "another tenant cannot read it")
	list, err := s.List(ctxFor("A"), task)
	require.NoError(t, err)
	require.Len(t, list, 1)
	assert.Nil(t, list[0].Data, "listing does not load bytes")
}

func TestUploadLink_SingleUseAndBoundToTask(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	token, _, err := s.NewUploadLink(ctxFor("A"), task)
	require.NoError(t, err)

	a, err := s.AddWithLink(context.Background(), token, "shot.png", pngBytes(t))
	require.NoError(t, err)
	assert.Equal(t, task, a.TaskID)
	assert.Equal(t, "A", a.TenantID, "tenant comes from the link, not the request")

	_, err = s.AddWithLink(context.Background(), token, "again.png", pngBytes(t))
	require.ErrorIs(t, err, attachment.ErrLinkInvalid, "a link works once")
	_, err = s.AddWithLink(context.Background(), "bogus", "x.png", pngBytes(t))
	require.ErrorIs(t, err, attachment.ErrLinkInvalid)
}

func TestAdd_WithBlobs_StoresOutsideMongo(t *testing.T) {
	blobs, objects := newBlobs(t)
	s := newSvc(t).WithBlobs(blobs)
	task := bson.NewObjectID()
	a, err := s.Add(ctxFor("A"), task, "shot.png", pngBytes(t))
	require.NoError(t, err)
	require.NotEmpty(t, a.Key)
	assert.Contains(t, a.Key, "A/"+task.Hex()+"/", "key scoped by tenant and task")
	assert.Len(t, objects.data, 1)

	got, err := s.Get(ctxFor("A"), a.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, got.Data, "bytes are not in MongoDB")
	u, err := s.URL(ctxFor("A"), got)
	require.NoError(t, err)
	assert.Equal(t, "https://r2.example/"+a.Key, u)

	_, err = s.Delete(ctxFor("A"), a.ID.Hex())
	require.NoError(t, err)
	assert.Empty(t, objects.data, "object removed with the record")
}
