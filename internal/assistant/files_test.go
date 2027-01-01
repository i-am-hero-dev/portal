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

type fakeFiles struct {
	added []string
	held  map[string]*attachment.Attachment
}

func (f *fakeFiles) SupportsDirectUploads() bool { return f.held != nil }

func (f *fakeFiles) Held(_ context.Context, token string) (*attachment.Attachment, error) {
	if a := f.held[token]; a != nil {
		return a, nil
	}
	return nil, attachment.ErrHeldGone
}

func (f *fakeFiles) Take(ctx context.Context, token string, _ bson.ObjectID) (*attachment.Attachment, error) {
	a, err := f.Held(ctx, token)
	delete(f.held, token)
	return a, err
}

func (f *fakeFiles) Add(_ context.Context, _ bson.ObjectID, name string, _ []byte) (*attachment.Attachment, error) {
	f.added = append(f.added, name)
	return &attachment.Attachment{ID: bson.NewObjectID(), Name: name, ContentType: "image/png"}, nil
}

// png is the 8-byte PNG signature, enough for type sniffing.
var png = []byte("\x89PNG\r\n\x1a\n0000")

func TestService_CheckUploads(t *testing.T) {
	off := &Service{}
	require.Error(t, off.checkUploads(context.Background(), []Upload{{Name: "a.png", Data: png}}), "no file store: refused")
	require.NoError(t, off.checkUploads(context.Background(), nil))

	s := (&Service{}).WithFiles(&fakeFiles{})
	require.NoError(t, s.checkUploads(context.Background(), []Upload{{Name: "a.png", Data: png}, {Name: "n.md", Data: []byte("# hi")}}))
	assert.Error(t, s.checkUploads(context.Background(), make([]Upload, MaxFiles+1)), "too many")
	err := s.checkUploads(context.Background(), []Upload{{Name: "n.md", Data: []byte("# hi")}, {Name: "x.exe", Data: []byte("MZ\x90\x00binary\x00\x01")}})
	assert.ErrorContains(t, err, "x.exe was not attached: attach images", "the bad one of several is named")
	big := append(append([]byte{}, png...), bytes.Repeat([]byte{0}, MaxFilesBytes)...)
	assert.Error(t, s.checkUploads(context.Background(), []Upload{{Name: "big.png", Data: big}}), "over 5 MB")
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

func TestService_HeldUploads(t *testing.T) {
	ctx := context.Background()
	ff := &fakeFiles{held: map[string]*attachment.Attachment{
		"small": {ID: bson.NewObjectID(), Name: "a.png", ContentType: "image/png", Size: len(png), Data: png},
		"big":   {ID: bson.NewObjectID(), Name: "b.png", ContentType: "image/png", Size: MaxFilesBytes},
	}}
	s := (&Service{}).WithFiles(ff)
	require.True(t, s.directFiles())
	require.ErrorIs(t, s.checkUploads(ctx, []Upload{{Token: "gone"}}), attachment.ErrHeldGone)
	require.Error(t, s.checkUploads(ctx, []Upload{{Token: "small"}, {Token: "big"}}), "over 5 MB together")
	require.NoError(t, s.checkUploads(ctx, []Upload{{Token: "small"}}))

	refs, wire, err := s.storeUploads(ctx, bson.NewObjectID(), []Upload{{Token: "small"}})
	require.NoError(t, err)
	assert.Equal(t, "a.png", refs[0].Name)
	assert.Equal(t, png, wire[0].Data, "the runner gets the bytes")
	assert.Empty(t, ff.added)
}
