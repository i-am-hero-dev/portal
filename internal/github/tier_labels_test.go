package github

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestMakeLabel_AnExistingOrRefusedLabelIsNoError(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		fails  bool
	}{
		"created":   {http.StatusCreated, false},
		"exists":    {http.StatusUnprocessableEntity, false},
		"refused":   {http.StatusForbidden, false},
		"no answer": {http.StatusBadGateway, true},
	} {
		t.Run(name, func(t *testing.T) {
			b64, key := testKey(t)
			var asked map[string]any
			base := fakeGitHub(t, key, &asked)
			defer base.Close()
			posted := false
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method+" "+r.URL.Path != "POST /repos/acme/portal/labels" {
					base.Config.Handler.ServeHTTP(w, r)
					return
				}
				posted = true
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(`{}`))
			}))
			defer srv.Close()
			c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
			require.NoError(t, err)
			c.APIURL = srv.URL
			repo, err := TierLabelAPI{App: c}.Open(context.Background(), "alice", bson.NewObjectID(), "acme/portal")
			require.NoError(t, err)
			err = repo.MakeLabel(context.Background(), "tier:fix", "1d76db")
			assert.Equal(t, tc.fails, err != nil, "%v", err)
			assert.True(t, posted)
		})
	}
}

// The labels of a pull request are read without its files.
func TestPullLabels_ReadsOnlyThePullRequest(t *testing.T) {
	for name, tc := range map[string]struct {
		status int
		body   string
		open   bool
		labels []string
	}{
		"open": {http.StatusOK, `{"state":"open","labels":[{"name":"tier:fix"}]}`, true, []string{"tier:fix"}},
		"gone": {http.StatusNotFound, `{}`, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			b64, key := testKey(t)
			var asked map[string]any
			base := fakeGitHub(t, key, &asked)
			defer base.Close()
			var paths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if !strings.HasPrefix(r.URL.Path, "/repos/acme/portal/pulls/") {
					base.Config.Handler.ServeHTTP(w, r)
					return
				}
				paths = append(paths, r.URL.Path)
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			c, err := NewAppClient("123", b64, bound(t, bindings{42: {"alice"}}))
			require.NoError(t, err)
			c.APIURL = srv.URL
			repo, err := TierLabelAPI{App: c}.Open(context.Background(), "alice", bson.NewObjectID(), "acme/portal")
			require.NoError(t, err)
			open, labels, err := repo.PullLabels(context.Background(), 7)
			require.NoError(t, err)
			assert.Equal(t, tc.open, open)
			assert.Equal(t, tc.labels, labels)
			assert.Equal(t, []string{"/repos/acme/portal/pulls/7"}, paths)
		})
	}
}
