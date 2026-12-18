package push

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

type rig struct {
	t     *testing.T
	root  string
	rcv   *Receiver
	srv   *httptest.Server
	clock time.Time
}

func newRig(t *testing.T) *rig {
	t.Helper()
	root := t.TempDir()
	g := &rig{t: t, root: root, clock: t0}
	g.rcv = &Receiver{Root: root, Store: OpenStore(filepath.Join(t.TempDir(), "g.json")), Log: zap.NewNop(), Now: func() time.Time { return g.clock }}
	mux := http.NewServeMux()
	g.rcv.Register(mux)
	g.srv = httptest.NewServer(mux)
	t.Cleanup(g.srv.Close)
	return g
}

// pair makes a grant for target and returns its push token.
func (g *rig) pair(target string) string {
	g.t.Helper()
	code, err := g.rcv.Store.NewCode(target, g.clock)
	require.NoError(g.t, err)
	res := g.do("POST", "/push/enroll", "", mustJSON(map[string]string{"code": code}), nil)
	require.Equal(g.t, http.StatusOK, res.StatusCode)
	var out EnrollReply
	require.NoError(g.t, json.Unmarshal(res.Body, &out))
	require.Equal(g.t, target, out.Target)
	return out.Token
}

func mustJSON(v any) []byte {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

func (g *rig) do(method, p, token string, body []byte, hdr map[string]string) *reply {
	g.t.Helper()
	req, err := http.NewRequest(method, g.srv.URL+p, bytes.NewReader(body))
	require.NoError(g.t, err)
	if token != "" {
		req.Header.Set("X-Push-Token", token)
	}
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultClient.Do(req)
	require.NoError(g.t, err)
	defer func() { _ = res.Body.Close() }()
	b, err := io.ReadAll(res.Body)
	require.NoError(g.t, err)
	return &reply{StatusCode: res.StatusCode, Body: b}
}

// reply is a response read to the end and closed.
type reply struct {
	StatusCode int
	Body       []byte
}

func sum(s string) string {
	h := sha256.Sum256([]byte(s))
	return hex.EncodeToString(h[:])
}

func (g *rig) put(token, p, body string) *reply {
	return g.do("PUT", "/push/file/"+p, token, []byte(body), map[string]string{"X-Content-SHA256": sum(body)})
}

func (g *rig) read(rel string) string {
	b, err := os.ReadFile(filepath.Join(g.root, filepath.FromSlash(rel)))
	require.NoError(g.t, err)
	return string(b)
}

func TestReceiver_RoutesNeedAValidToken(t *testing.T) {
	g := newRig(t)
	for _, c := range []struct{ m, p string }{{"POST", "/push/manifest"}, {"PUT", "/push/file/a.md"}, {"DELETE", "/push/file/a.md"}} {
		assert.Equal(t, http.StatusUnauthorized, g.do(c.m, c.p, "", nil, nil).StatusCode, c.m)
		assert.Equal(t, http.StatusUnauthorized, g.do(c.m, c.p, "ihp_wrong", nil, nil).StatusCode, c.m)
	}
	assert.Equal(t, http.StatusForbidden, g.do("POST", "/push/enroll", "", mustJSON(map[string]string{"code": "bad"}), nil).StatusCode)
}

func TestReceiver_PutWritesTheFileAtomicallyIntoTheTargetFolder(t *testing.T) {
	g := newRig(t)
	tok := g.pair("work")
	require.Equal(t, http.StatusNoContent, g.put(tok, "notes/a.md", "alpha").StatusCode)
	assert.Equal(t, "alpha", g.read("work/notes/a.md"))
	require.Equal(t, http.StatusNoContent, g.put(tok, "notes/a.md", "alpha v2").StatusCode)
	assert.Equal(t, "alpha v2", g.read("work/notes/a.md"))
	ents, err := os.ReadDir(filepath.Join(g.root, "work", "notes"))
	require.NoError(t, err)
	assert.Len(t, ents, 1, "no temp file is left behind")
}

func TestReceiver_AWrongHashChangesNothing(t *testing.T) {
	g := newRig(t)
	tok := g.pair("work")
	require.Equal(t, http.StatusNoContent, g.put(tok, "a.md", "good").StatusCode)
	res := g.do("PUT", "/push/file/a.md", tok, []byte("tampered"), map[string]string{"X-Content-SHA256": sum("other")})
	assert.Equal(t, http.StatusUnprocessableEntity, res.StatusCode)
	assert.Equal(t, "good", g.read("work/a.md"), "the old file is intact")
	ents, _ := os.ReadDir(filepath.Join(g.root, "work"))
	assert.Len(t, ents, 1, "and no temp file is left")
	res = g.do("PUT", "/push/file/b.md", tok, []byte("x"), nil)
	assert.Equal(t, http.StatusBadRequest, res.StatusCode, "no hash header")
}

func TestReceiver_RefusesBadNames(t *testing.T) {
	g := newRig(t)
	tok := g.pair("work")
	for _, p := range []string{".env", "x/.env.local", ".git/config", "a/.hidden/b.md", ".trash/x.md", "a%5Cb.md", "a/%2e%2e/b.md", "%2e%2e/escape.md", "a%00b.md"} {
		res := g.put(tok, p, "x")
		assert.GreaterOrEqual(t, res.StatusCode, 300, p)
		assert.NotEqual(t, http.StatusNoContent, res.StatusCode, p)
	}
	for _, p := range []string{"", "..", "../x", "/abs", "a/../b", ".env", "a/.git", "a\\b", strings.Repeat("a", 1025)} {
		assert.Error(t, guardPath(p), p)
	}
	assert.NoError(t, guardPath("Папка/нотатка 1.md"))
	_, err := os.Stat(filepath.Join(g.root, "escape.md"))
	assert.True(t, os.IsNotExist(err))
}

func TestReceiver_NeverWritesThroughASymlink(t *testing.T) {
	g := newRig(t)
	tok := g.pair("work")
	outside := t.TempDir()
	require.NoError(t, os.MkdirAll(filepath.Join(g.root, "work"), 0o750))
	require.NoError(t, os.Symlink(outside, filepath.Join(g.root, "work", "dir")))
	require.NoError(t, os.WriteFile(filepath.Join(outside, "victim.md"), []byte("keep"), 0o600))
	require.NoError(t, os.Symlink(filepath.Join(outside, "victim.md"), filepath.Join(g.root, "work", "file.md")))

	assert.Equal(t, http.StatusConflict, g.put(tok, "dir/new.md", "x").StatusCode)
	assert.Equal(t, http.StatusConflict, g.put(tok, "file.md", "x").StatusCode)
	assert.Equal(t, http.StatusConflict, g.do("DELETE", "/push/file/file.md", tok, nil, nil).StatusCode)
	b, _ := os.ReadFile(filepath.Join(outside, "victim.md"))
	assert.Equal(t, "keep", string(b))
	_, err := os.Stat(filepath.Join(outside, "new.md"))
	assert.True(t, os.IsNotExist(err))
}

func TestReceiver_ATokenReachesOnlyItsOwnFolder(t *testing.T) {
	g := newRig(t)
	work, home := g.pair("work"), g.pair("home")
	require.Equal(t, http.StatusNoContent, g.put(work, "a.md", "w").StatusCode)
	require.Equal(t, http.StatusNoContent, g.put(home, "a.md", "h").StatusCode)
	assert.Equal(t, "w", g.read("work/a.md"))
	assert.Equal(t, "h", g.read("home/a.md"))
}

func TestReceiver_ManifestSaysWhatToUploadAndDelete(t *testing.T) {
	g := newRig(t)
	tok := g.pair("work")
	require.Equal(t, http.StatusNoContent, g.put(tok, "keep.md", "same").StatusCode)
	require.Equal(t, http.StatusNoContent, g.put(tok, "change.md", "old").StatusCode)
	require.Equal(t, http.StatusNoContent, g.put(tok, "gone.md", "bye").StatusCode)

	req := ManifestRequest{Files: []Entry{
		{Path: "keep.md", SHA256: sum("same")}, {Path: "change.md", SHA256: sum("new")}, {Path: "fresh.md", SHA256: sum("f")},
	}}
	res := g.do("POST", "/push/manifest", tok, mustJSON(req), nil)
	require.Equal(t, http.StatusOK, res.StatusCode)
	var pl Plan
	require.NoError(t, json.Unmarshal(res.Body, &pl))
	assert.Equal(t, []string{"change.md", "fresh.md"}, pl.Upload)
	assert.Equal(t, []string{"gone.md"}, pl.Delete)

	bad := ManifestRequest{Files: []Entry{{Path: "../x", SHA256: sum("x")}}}
	assert.Equal(t, http.StatusBadRequest, g.do("POST", "/push/manifest", tok, mustJSON(bad), nil).StatusCode)
}

func TestReceiver_DeleteMovesToTrashAndTheTrashIsPurgedAfterTwoWeeks(t *testing.T) {
	g := newRig(t)
	tok := g.pair("work")
	require.Equal(t, http.StatusNoContent, g.put(tok, "d/a.md", "precious").StatusCode)
	require.Equal(t, http.StatusNoContent, g.do("DELETE", "/push/file/d/a.md", tok, nil, nil).StatusCode)
	_, err := os.Stat(filepath.Join(g.root, "work", "d", "a.md"))
	assert.True(t, os.IsNotExist(err))
	stamp := t0.Format(trashStamp)
	assert.Equal(t, "precious", g.read("work/.trash/"+stamp+"/d/a.md"))
	assert.Equal(t, http.StatusNoContent, g.do("DELETE", "/push/file/d/a.md", tok, nil, nil).StatusCode, "a repeated delete is fine")

	// The trash is not part of the mirror: the manifest neither lists nor deletes it.
	res := g.do("POST", "/push/manifest", tok, mustJSON(ManifestRequest{}), nil)
	var pl Plan
	require.NoError(t, json.Unmarshal(res.Body, &pl))
	assert.Empty(t, pl.Delete)

	g.clock = t0.Add(trashKeep - time.Hour)
	g.do("POST", "/push/manifest", tok, mustJSON(ManifestRequest{}), nil)
	assert.Equal(t, "precious", g.read("work/.trash/"+stamp+"/d/a.md"), "kept before 14 days")
	g.clock = t0.Add(trashKeep + time.Hour)
	g.do("POST", "/push/manifest", tok, mustJSON(ManifestRequest{}), nil)
	_, err = os.Stat(filepath.Join(g.root, "work", ".trash", stamp))
	assert.True(t, os.IsNotExist(err), "purged after 14 days")
}

func TestReceiver_SizeLimits(t *testing.T) {
	g := newRig(t)
	g.rcv.MaxMirrorBytes = 10
	tok := g.pair("work")
	require.Equal(t, http.StatusNoContent, g.put(tok, "a.md", "123456").StatusCode)
	assert.Equal(t, http.StatusInsufficientStorage, g.put(tok, "b.md", "123456").StatusCode)
	assert.Equal(t, http.StatusNoContent, g.put(tok, "c.md", "123").StatusCode)

	req, err := http.NewRequest("PUT", g.srv.URL+"/push/file/big.md", strings.NewReader("x"))
	require.NoError(t, err)
	req.ContentLength = DefaultMaxFileBytes + 1
	req.Header.Set("X-Push-Token", tok)
	req.Header.Set("X-Content-SHA256", sum("x"))
	res, err := http.DefaultClient.Do(req)
	if err == nil { // the client may refuse the length mismatch itself
		defer func() { _ = res.Body.Close() }()
		assert.Equal(t, http.StatusRequestEntityTooLarge, res.StatusCode)
	}
}
