package github

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
)

func TestScanAPI_ReadsThePatchesOfACommit(t *testing.T) {
	b64, _ := testKey(t)
	asked := map[string]any{}
	base := branchServer(t, b64, 2, &asked)
	one, two := strings.Repeat("1", 40), strings.Repeat("2", 40)
	three, four, five := strings.Repeat("3", 40), strings.Repeat("4", 40), strings.Repeat("5", 40)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/repos/acme/portal/commits/" + one:
			_, _ = w.Write([]byte(`{"parents":[{"sha":"a"}],"files":[{"filename":"a.go","patch":"@@ -0,0 +1 @@\n+x","additions":1},{"filename":"big.json","additions":90000},{"filename":"logo.png"}]}`))
		case "/repos/acme/portal/commits/" + two:
			files := make([]map[string]any, MaxCommitFiles)
			assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"parents": []any{map[string]any{}, map[string]any{}}, "files": files}))
		case "/repos/acme/portal/commits/" + three:
			_, _ = w.Write(bytes.Repeat([]byte(" "), compareMaxBytes+1))
		case "/repos/acme/portal/commits/" + four:
			w.WriteHeader(http.StatusUnprocessableEntity)
		case "/repos/acme/portal/commits/" + five:
			w.WriteHeader(http.StatusBadGateway)
		default:
			base.Config.Handler.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	app, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
	require.NoError(t, err)
	app.APIURL = srv.URL
	ctx := context.Background()
	repo, err := ScanAPI{App: app}.OpenScan(ctx, "alice", bson.NewObjectID(), "acme/portal")
	require.NoError(t, err)
	assert.Equal(t, map[string]any{"contents": "read", "checks": "read"}, asked["permissions"])

	head, err := repo.Head(ctx)
	require.NoError(t, err)
	assert.Equal(t, tierMainSHA, head)
	shas, total, known, err := repo.Between(ctx, productionSHA, head, 5)
	require.NoError(t, err)
	assert.True(t, known)
	assert.Equal(t, 2, total)
	assert.Len(t, shas, 2)

	c, err := repo.Commit(ctx, one)
	require.NoError(t, err)
	assert.Equal(t, &secscan.Commit{All: true, Parents: []string{"a"}, Files: []secscan.File{{Path: "a.go", Patch: "@@ -0,0 +1 @@\n+x", Added: 1}, {Path: "big.json", Added: 90000}, {Path: "logo.png"}}}, c)
	c, err = repo.Commit(ctx, two)
	require.NoError(t, err)
	assert.Len(t, c.Parents, 2)
	assert.False(t, c.All, "GitHub may have more files")
	for _, sha := range []string{three, four} {
		_, err = repo.Commit(ctx, sha)
		require.ErrorIs(t, err, secscan.ErrUnreadable)
	}
	_, err = repo.Commit(ctx, five)
	require.Error(t, err)
	require.NotErrorIs(t, err, secscan.ErrUnreadable, "it may work later")
	_, err = repo.Commit(ctx, "main")
	require.Error(t, err)

	_, err = ScanAPI{App: app}.OpenScan(ctx, "bob", bson.NewObjectID(), "acme/portal")
	require.ErrorIs(t, err, secscan.ErrNoAccess)
}
