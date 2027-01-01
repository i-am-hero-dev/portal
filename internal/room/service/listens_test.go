package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room/model"
	"iamhero.dev/pkg/errx"
)

func TestService_Listens(t *testing.T) {
	a, b, c, d := idOf("a"), idOf("b"), idOf("c"), idOf("d")
	e := newMemberEnv(t, fakeSessions{a: open(a, ""), b: open(b, ""), c: open(c, ""), d: open(d, "")}, "DEMO")
	e.act.session[a] = []model.Hit{{Session: a, Room: "DEMO", Why: model.WhyHeldTask}}
	require.NoError(t, e.svc.Join(ctx1, "DEMO", b))
	_, err := e.svc.Post(ctx1, postAs("DEMO", "hello", c))
	require.NoError(t, err)
	listens := func(session string) bool {
		ok, lerr := e.svc.Listens(ctx1, "#demo", session)
		require.NoError(t, lerr)
		return ok
	}
	assert.True(t, listens(a), "active in it")
	assert.True(t, listens(b), "joined")
	assert.True(t, listens(c), "spoke there")
	assert.False(t, listens(d))
	require.NoError(t, e.svc.Leave(ctx1, "DEMO", c))
	assert.False(t, listens(c), "left after speaking")
	_, err = e.svc.Listens(ctx1, "not a room", a)
	assert.Equal(t, 422, errx.HTTPStatus(err))
}
