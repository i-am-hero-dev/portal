package github

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// The rules come from the head of the default branch; no file is no rules, and
// an installation of another tenant gives an error.
func TestQuestionRules_Read(t *testing.T) {
	b64, _ := testKey(t)
	var refs []string
	tier := tierServer(t, b64, false, &refs)
	withFile := true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/acme/portal/contents/"+QuestionRulesPath {
			tier.Config.Handler.ServeHTTP(w, r)
			return
		}
		refs = append(refs, r.URL.Query().Get("ref"))
		if !withFile {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_, _ = w.Write([]byte(`{"type":"file","encoding":"base64","content":"` + base64.StdEncoding.EncodeToString([]byte("- Run the matrix.\n")) + `"}`))
	}))
	t.Cleanup(srv.Close)
	rules := QuestionRules{App: tierFiles(t, srv, b64).App}

	got, err := rules.Read(context.Background(), "alice", "acme/portal")
	require.NoError(t, err)
	assert.Equal(t, "- Run the matrix.\n", got)
	assert.Equal(t, []string{tierMainSHA}, refs)

	withFile = false
	got, err = rules.Read(context.Background(), "alice", "acme/portal")
	require.NoError(t, err)
	assert.Empty(t, got)
	_, err = rules.Read(context.Background(), "mallory", "acme/portal")
	require.ErrorIs(t, err, ErrAppNoAccess)
	_, err = rules.Read(context.Background(), "alice", "nope")
	require.Error(t, err)
}
