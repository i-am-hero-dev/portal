package handlers_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/apitoken"
	"iamhero.dev/internal/apitoken/model"
	"iamhero.dev/pkg/dockertool"
	"iamhero.dev/pkg/utc"
)

func (e *env) seedTokens() (computer, other *model.Token) {
	computer = &model.Token{ID: bson.NewObjectID(), Name: "hook @ MacBook", Prefix: "ihr_aaaa", Purpose: apitoken.PurposeComputer, CreatedAt: utc.Now()}
	other = &model.Token{ID: bson.NewObjectID(), Name: "backup script", Prefix: "ihr_bbbb", CreatedAt: utc.Now()}
	e.tok.stored = []*model.Token{computer, other}
	return computer, other
}

func TestComputers_RevokeTakesTheTokenAway(t *testing.T) {
	e := newEnv(t)
	computer, other := e.seedTokens()
	resp, err := e.app.Test(owner(http.MethodDelete, "/settings/hook-login/tokens/"+computer.ID.Hex(), nil), dockertool.RequestLimit)
	require.NoError(t, err)
	require.NoError(t, resp.Body.Close())
	require.Equal(t, http.StatusOK, resp.StatusCode)
	// The list is the Computers card on the Access page: go back to it.
	assert.Equal(t, "settings-list-tokens", resp.Header.Get("HX-Trigger"))
	assert.Equal(t, []*model.Token{other}, e.tok.stored)

	// Not a way to revoke a token that is not a computer's.
	status, _ := e.do(t, owner(http.MethodDelete, "/settings/hook-login/tokens/"+other.ID.Hex(), nil))
	assert.Equal(t, http.StatusNotFound, status)
	assert.Len(t, e.tok.stored, 1)
}
