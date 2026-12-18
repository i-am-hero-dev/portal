package push

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// syncRig is a source folder, a vault host (the real receiver) and a Syncer
// between them.
type syncRig struct {
	*rig
	src string
	s   *Syncer
}

func newSyncRig(t *testing.T, include ...string) *syncRig {
	t.Helper()
	g := newRig(t)
	tok := g.pair("work")
	src := t.TempDir()
	return &syncRig{rig: g, src: src, s: &Syncer{
		Dir: src, Filter: Filter{Include: include},
		Client: &Client{BaseURL: g.srv.URL, Token: tok}, Log: zap.NewNop(),
	}}
}

func (r *syncRig) once() Result {
	r.t.Helper()
	res, err := r.s.Once(context.Background())
	require.NoError(r.t, err)
	return res
}

func TestSync_FirstPassCopiesTheIncludedFolderAndSecondPassSendsNothing(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "alpha")
	write(t, r.src, "docs/deep/b.md", "beta")
	write(t, r.src, "private/c.md", "never")
	write(t, r.src, "docs/.env", "SECRET=1")

	res := r.once()
	assert.Equal(t, 2, res.Uploaded)
	assert.Equal(t, "alpha", r.read("work/docs/a.md"))
	assert.Equal(t, "beta", r.read("work/docs/deep/b.md"))
	_, err := os.Stat(filepath.Join(r.root, "work", "private"))
	assert.True(t, os.IsNotExist(err), "folders outside --include never leave the machine")
	_, err = os.Stat(filepath.Join(r.root, "work", "docs", ".env"))
	assert.True(t, os.IsNotExist(err))

	res = r.once()
	assert.Zero(t, res.Uploaded+res.Deleted, "an unchanged folder sends nothing")
}

func TestSync_ChangeAndDeleteAreMirrored(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "v1")
	write(t, r.src, "docs/gone.md", "bye")
	r.once()

	write(t, r.src, "docs/a.md", "v2 longer")
	require.NoError(t, os.Remove(filepath.Join(r.src, "docs", "gone.md")))
	res := r.once()
	assert.Equal(t, 1, res.Uploaded)
	assert.Equal(t, 1, res.Deleted)
	assert.Equal(t, "v2 longer", r.read("work/docs/a.md"))
	_, err := os.Stat(filepath.Join(r.root, "work", "docs", "gone.md"))
	assert.True(t, os.IsNotExist(err))
	entries, err := os.ReadDir(filepath.Join(r.root, "work", ".trash"))
	require.NoError(t, err)
	assert.Len(t, entries, 1, "the deleted file is in the trash, not gone")
}

func TestSync_AnEditOnTheHostIsOverwrittenByTheSource(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "source")
	r.once()
	require.NoError(t, os.WriteFile(filepath.Join(r.root, "work", "docs", "a.md"), []byte("edited on the host"), 0o600))
	r.once()
	assert.Equal(t, "source", r.read("work/docs/a.md"), "the host copy is a mirror, never a second writer")
}

func TestSync_ARevokedTokenEndsThePassWithAnError(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "x")
	require.NoError(t, r.rcv.Store.Revoke("work"))
	_, err := r.s.Once(context.Background())
	var se *StatusError
	require.ErrorAs(t, err, &se)
	assert.Equal(t, http.StatusUnauthorized, se.Code)
}

func TestSync_AnUnreachableHostEndsThePass(t *testing.T) {
	r := newSyncRig(t, "docs")
	write(t, r.src, "docs/a.md", "x")
	r.srv.Close()
	_, err := r.s.Once(context.Background())
	require.ErrorIs(t, err, ErrUnreachable)
}

func TestSync_NoIncludeSendsNothing(t *testing.T) {
	r := newSyncRig(t)
	write(t, r.src, "a.md", "x")
	_, err := r.s.Once(context.Background())
	require.ErrorContains(t, err, "--include")
}

func TestEnroll_NeedsHTTPSExceptOnLocalhost(t *testing.T) {
	_, err := Enroll(context.Background(), "http://files.example.com", "c", nil)
	require.ErrorContains(t, err, "https")
	g := newRig(t)
	code, err := g.rcv.Store.NewCode("work", g.clock)
	require.NoError(t, err)
	st, err := Enroll(context.Background(), g.srv.URL, code, nil)
	require.NoError(t, err)
	assert.Equal(t, "work", st.Target)
	_, err = Enroll(context.Background(), g.srv.URL, code, nil)
	require.Error(t, err, "a code works once")
}

func TestState_RoundTripWithOwnerOnlyMode(t *testing.T) {
	p := filepath.Join(t.TempDir(), "d", "push.json")
	require.NoError(t, SaveState(p, &ClientState{To: "https://f.example.com", Token: "ihp_x", Target: "work"}))
	st, err := LoadState(p)
	require.NoError(t, err)
	assert.Equal(t, "work", st.Target)
	fi, err := os.Stat(p)
	require.NoError(t, err)
	assert.Equal(t, os.FileMode(0o600), fi.Mode().Perm())
	_, err = LoadState(filepath.Join(t.TempDir(), "none.json"))
	require.ErrorContains(t, err, "enroll")
}
