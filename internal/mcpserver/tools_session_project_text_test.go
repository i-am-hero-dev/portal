package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/pkg/errx"
)

// project_key says where the message belongs; it does not hide a task of another
// project in the text.
func TestProjectMessage_TheTextIsCheckedToo(t *testing.T) {
	r := newProjectRig(t)
	send := func(text string) error {
		_, _, err := mcpserver.SendSessionMessage(r.s, context.Background(), nil, mcpserver.SendSessionMessageIn{SessionID: "d1", ProjectKey: "DEMO", Text: text})
		return err
	}
	err := send("FILM-3 is yours")
	require.ErrorContains(t, err, "works in DEMO, not in FILM")
	assert.Equal(t, 409, errx.HTTPStatus(err))
	assert.Empty(t, r.msgs.to)
	require.NoError(t, send("are you free?"))
	require.NoError(t, send("DEMO-1 is next"))
	assert.Len(t, r.msgs.to, 2)
}
