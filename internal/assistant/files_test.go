package assistant

import (
	"bytes"
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
)

type fakeFiles struct{ added []string }

func (f *fakeFiles) Add(_ context.Context, _ bson.ObjectID, name string, _ []byte) (*attachment.Attachment, error) {
	f.added = append(f.added, name)
	return &attachment.Attachment{ID: bson.NewObjectID(), Name: name, ContentType: "image/png"}, nil
}

// png is the 8-byte PNG signature, enough for type sniffing.
var png = []byte("\x89PNG\r\n\x1a\n0000")

func TestService_CheckUploads(t *testing.T) {
	off := &Service{}
	require.Error(t, off.checkUploads([]Upload{{Name: "a.png", Data: png}}), "no file store: refused")
	require.NoError(t, off.checkUploads(nil))

	s := (&Service{}).WithFiles(&fakeFiles{})
	require.NoError(t, s.checkUploads([]Upload{{Name: "a.png", Data: png}, {Name: "n.md", Data: []byte("# hi")}}))
	assert.Error(t, s.checkUploads(make([]Upload, MaxFiles+1)), "too many")
	assert.Error(t, s.checkUploads([]Upload{{Name: "x.exe", Data: []byte("MZ\x90\x00binary\x00\x01")}}), "bad type")
	big := append(append([]byte{}, png...), bytes.Repeat([]byte{0}, MaxFilesBytes)...)
	assert.Error(t, s.checkUploads([]Upload{{Name: "big.png", Data: big}}), "over 5 MB")
}

func TestService_StoreUploads_RefsAndWireFiles(t *testing.T) {
	ff := &fakeFiles{}
	s := (&Service{}).WithFiles(ff)
	refs, wire, err := s.storeUploads(context.Background(), bson.NewObjectID(), []Upload{{Name: "a.png", Data: png}})
	require.NoError(t, err)
	require.Len(t, refs, 1)
	assert.True(t, refs[0].IsImage())
	assert.Equal(t, png, wire[0].Data)
	assert.Equal(t, []string{"a.png"}, ff.added)
}
