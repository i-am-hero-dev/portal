package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/pkg/errx"
)

// The path names the tenant and the member, the session who asks.
func TestRemoveMember_ByTheSignedInOwner(t *testing.T) {
	app, svc := linkApp(t)
	svc.EXPECT().Remove(mock.Anything, "team", "alice", "bob").Return(nil).Once()
	resp, _ := call(t, app, http.MethodDelete, "/settings/tenants/team/members/bob", "alice", nil)
	assert.Equal(t, http.StatusOK, resp.StatusCode)

	svc.EXPECT().Remove(mock.Anything, "team", "bob", "alice").Return(errx.Forbidden("only the owner removes members")).Once()
	resp, body := call(t, app, http.MethodDelete, "/settings/tenants/team/members/alice", "bob", nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Contains(t, body, "only the owner")

	resp, _ = call(t, app, http.MethodDelete, "/settings/tenants/team/members/bob", "", nil)
	assert.NotEqual(t, http.StatusOK, resp.StatusCode, "nobody is signed in")
}

func TestLeave_TheSignedInPersonGoes(t *testing.T) {
	app, svc := linkApp(t)
	svc.EXPECT().Leave(mock.Anything, "team", "bob").Return(nil).Once()
	resp, _ := call(t, app, http.MethodPost, "/settings/tenants/team/leave", "bob", nil)
	assert.Equal(t, http.StatusNoContent, resp.StatusCode)
	assert.Equal(t, "/settings/tenants", resp.Header.Get("HX-Redirect"))

	svc.EXPECT().Leave(mock.Anything, "team", "alice").Return(errx.Forbidden("the owner cannot leave")).Once()
	resp, _ = call(t, app, http.MethodPost, "/settings/tenants/team/leave", "alice", nil)
	assert.Equal(t, http.StatusForbidden, resp.StatusCode)
	assert.Empty(t, resp.Header.Get("HX-Redirect"))
}
