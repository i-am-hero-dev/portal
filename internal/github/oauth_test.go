package github

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/ghinstall"
)

func TestOAuthClient_UserInstallations(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login/oauth/access_token":
			require.NoError(t, r.ParseForm())
			if r.PostForm.Get("client_secret") != "sec" || r.PostForm.Get("code") != "good" {
				_ = json.NewEncoder(w).Encode(map[string]string{"error": "bad_verification_code"})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]string{"access_token": "utok"})
		case "/user/memberships/orgs/acme-admin":
			_, _ = w.Write([]byte(`{"state":"active","role":"admin"}`))
		case "/user/memberships/orgs/acme-member":
			_, _ = w.Write([]byte(`{"state":"active","role":"member"}`))
		case "/user/memberships/orgs/acme-pending":
			_, _ = w.Write([]byte(`{"state":"pending","role":"admin"}`))
		case "/user", "/user/installations":
			if r.Header.Get("Authorization") != "Bearer utok" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if r.URL.Path == "/user" {
				_, _ = w.Write([]byte(`{"login":"tggo"}`))
				return
			}
			_, _ = w.Write([]byte(`{"installations":[
				{"id":113912133,"account":{"login":"tggo","type":"User"}},
				{"id":5,"account":{"login":"someone-else","type":"User"}},
				{"id":6,"account":{"login":"acme-admin","type":"Organization"}},
				{"id":7,"account":{"login":"acme-member","type":"Organization"}},
				{"id":8,"account":{"login":"acme-pending","type":"Organization"}},
				{"id":9,"account":{"login":"acme-no-permission","type":"Organization"}}]}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	c, err := NewOAuthClient("cid", "sec")
	require.NoError(t, err)
	c.WebURL, c.APIURL = srv.URL, srv.URL
	login, list, err := c.UserInstallations(context.Background(), "good")
	require.NoError(t, err)
	assert.Equal(t, "tggo", login)
	// IsOwner: own account and org admin yes; another user's account, a plain
	// member, a pending invite and an org GitHub will not answer for (App lacks
	// the Members permission) all no.
	assert.Equal(t, []ghinstall.UserInstallation{
		{ID: 113912133, AccountLogin: "tggo", AccountType: "User", IsOwner: true},
		{ID: 5, AccountLogin: "someone-else", AccountType: "User"},
		{ID: 6, AccountLogin: "acme-admin", AccountType: "Organization", IsOwner: true},
		{ID: 7, AccountLogin: "acme-member", AccountType: "Organization"},
		{ID: 8, AccountLogin: "acme-pending", AccountType: "Organization"},
		{ID: 9, AccountLogin: "acme-no-permission", AccountType: "Organization"},
	}, list)

	_, _, err = c.UserInstallations(context.Background(), "reused")
	require.ErrorIs(t, err, ghinstall.ErrBadCode)
	assert.Contains(t, c.AuthorizeURL("113912133"), "client_id=cid&state=113912133")

	_, err = NewOAuthClient("cid", "")
	require.Error(t, err)
}
