package signupnotice

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

// The owner's mail links to the new user's page on /admin, from the hub
// address configured for the waiter.
func TestMail_LinksToTheUsersAdminPage(t *testing.T) {
	m := &fakeMail{}
	a := &Activities{BaseURL: "https://hub.example.com/", Owners: []string{"owner@example.com"}, Mailer: m, Log: zap.NewNop()}
	in := sample()
	require.NoError(t, a.Mail(context.Background(), in))
	require.Len(t, m.sent, 1)
	assert.Contains(t, m.sent[0].body, `href="https://hub.example.com/admin/users/`+in.UserID+`"`)
}

// No hub address, an address that is not http(s), or an id that is not a
// plain id: no link, and the mail still goes out.
func TestAdminUserURL_OnlyPlainAddressesAndIDs(t *testing.T) {
	const id = "6b2473b4b900000000001b94"
	for name, tc := range map[string]struct{ base, id, want string }{
		"https":           {"https://hub.example.com", id, "https://hub.example.com/admin/users/" + id},
		"trailing slash":  {"http://localhost:3000/", id, "http://localhost:3000/admin/users/" + id},
		"no base":         {"", id, ""},
		"javascript base": {"javascript:alert(1)", id, ""},
		"no host":         {"https://", id, ""},
		"id with a path":  {"https://hub.example.com", "../x", ""},
		"upper case id":   {"https://hub.example.com", strings.ToUpper(id), ""},
		"empty id":        {"https://hub.example.com", "", ""},
	} {
		assert.Equal(t, tc.want, adminUserURL(tc.base, tc.id), name)
	}
	var b bytes.Buffer
	require.NoError(t, NoticeMail(sample(), "").Render(context.Background(), &b))
	assert.NotContains(t, b.String(), "admin page")
}
