package attachment

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment/mocks"
	jobmocks "iamhero.dev/internal/objectjob/mocks"
	"iamhero.dev/pkg/errx"
)

// A run's file that cannot be taken gets no grant, so nothing is uploaded or stored.
func TestPrepareRunUpload_RefusesBeforeTheUpload(t *testing.T) {
	blobs := struct {
		*mocks.Blobs
		*mocks.DirectBlobs
	}{mocks.NewBlobs(t), mocks.NewDirectBlobs(t)}
	s := &Service{blobs: blobs, direct: jobmocks.NewStagedUploads(t)} // it refuses before it reads or writes
	for size, want := range map[int]error{0: ErrType, MaxSize + 1: ErrTooBig} {
		_, err := s.PrepareRunUpload(context.Background(), bson.NewObjectID(), RunUpload{}, "big.txt", size)
		require.ErrorIs(t, err, want)
	}
	_, err := (&Service{}).PrepareRunUpload(context.Background(), bson.NewObjectID(), RunUpload{}, "note.txt", 1)
	require.Equal(t, 404, errx.HTTPStatus(err), "without a store for direct uploads")
	require.False(t, (*Service)(nil).SupportsDirectUploads(), "without an attachment service")
}
