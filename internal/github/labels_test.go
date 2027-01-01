package github

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/automerge"
	"iamhero.dev/internal/prpolicy"
	"iamhero.dev/pkg/utc"
)

func TestLabels(t *testing.T) {
	var calls []string
	status, limited := http.StatusOK, false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string][]string
		if r.Method == http.MethodPost {
			assert.NoError(t, json.NewDecoder(r.Body).Decode(&in))
			assert.Equal(t, map[string][]string{"labels": {"run ci/all"}}, in)
		}
		assert.Equal(t, "token t", r.Header.Get("Authorization"))
		calls = append(calls, r.Method+" "+r.URL.EscapedPath())
		if limited {
			w.Header().Set("X-RateLimit-Remaining", "0")
		}
		w.WriteHeader(status)
		_, err := w.Write([]byte(`[]`))
		assert.NoError(t, err)
	}))
	defer srv.Close()
	repo := mergeRepo{app: &AppClient{APIURL: srv.URL, http: srv.Client(), now: utc.Now}, token: "t", owner: "acme", name: "portal"}

	require.NoError(t, repo.Label(t.Context(), 7, "run ci/all"))
	require.NoError(t, repo.Unlabel(t.Context(), 7, "run ci/all"))
	assert.Equal(t, []string{"POST /repos/acme/portal/issues/7/labels", "DELETE /repos/acme/portal/issues/7/labels/run%20ci%2Fall"}, calls)

	status = http.StatusNotFound
	require.NoError(t, repo.Unlabel(t.Context(), 7, "run ci/all"), "it is not on")
	require.ErrorIs(t, repo.Label(t.Context(), 7, "run ci/all"), automerge.ErrLabelRefused)
	limited = true
	status = http.StatusForbidden
	require.NotErrorIs(t, repo.Label(t.Context(), 7, "run ci/all"), automerge.ErrLabelRefused, "a rate limit")
	require.ErrorIs(t, repo.Label(t.Context(), 7, "run ci/all"), automerge.ErrLabelNotAsked)
	limited = false
	require.ErrorIs(t, repo.Unlabel(t.Context(), 7, "run ci/all"), automerge.ErrLabelRefused)
	for _, status = range []int{http.StatusBadGateway, http.StatusTooManyRequests} {
		err := repo.Label(t.Context(), 7, "run ci/all")
		require.Error(t, err)
		require.NotErrorIs(t, err, automerge.ErrLabelRefused, "worth another try")
		require.Equal(t, status == http.StatusTooManyRequests, errors.Is(err, automerge.ErrLabelNotAsked), "after a 502 nobody knows")
	}
	require.Error(t, repo.Label(t.Context(), 0, "ci"))
	require.Error(t, repo.Label(t.Context(), 7, ""))
}

func TestRules_ReadsHowTheChecksStart(t *testing.T) {
	for name, tc := range map[string]struct {
		body string
		want prpolicy.CI
		err  string
	}{
		"no file":  {},
		"a label":  {body: "label: ci\ncheck: build\n", want: prpolicy.CI{Label: "ci", Check: "build"}},
		"unusable": {body: "label: ci\n", err: prpolicy.CIPath + " on the default branch cannot be used"},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch {
			case r.URL.Path == "/repos/acme/portal":
				_, err := w.Write([]byte(`{"default_branch":"trunk"}`))
				assert.NoError(t, err)
			case r.URL.Path == "/repos/acme/portal/git/ref/heads/trunk":
				_, err := w.Write([]byte(`{"object":{"sha":"` + mergeSHA + `"}}`))
				assert.NoError(t, err)
			case r.URL.Path == "/repos/acme/portal/contents/"+prpolicy.CIPath && tc.body != "":
				assert.Equal(t, mergeSHA, r.URL.Query().Get("ref"))
				assert.NoError(t, json.NewEncoder(w).Encode(map[string]any{"type": "file", "encoding": "base64", "content": []byte(tc.body)}))
			default:
				w.WriteHeader(http.StatusNotFound)
			}
		}))
		repo := mergeRepo{app: &AppClient{APIURL: srv.URL, http: srv.Client(), now: utc.Now}, token: "t", owner: "acme", name: "portal"}
		got, err := repo.Rules(t.Context())
		srv.Close()
		if tc.err != "" {
			require.ErrorIs(t, err, prpolicy.ErrUnusable, name)
			require.ErrorContains(t, err, tc.err, name)
			continue
		}
		require.NoError(t, err, name)
		assert.Equal(t, tc.want, got.CI, name)
	}
}
