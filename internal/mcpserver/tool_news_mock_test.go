package mcpserver_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
)

func TestToolNews_AnOutageChangesNothing(t *testing.T) {
	t.Parallel()
	stopped, m := mcpserver.NewLists(t)
	m.Close()
	down := mocks.NewToolLists(t)
	down.EXPECT().Read(mock.Anything, mock.Anything, mock.Anything).Return(errors.New("down"))
	down.EXPECT().Tell(mock.Anything, mock.Anything, mock.Anything, mock.Anything).Return(true, errors.New("down"))
	for _, lists := range []mcpserver.ToolLists{down, stopped} {
		app := mcpserver.HubOf(t, lists, "bbbb")
		assert.False(t, mcpserver.Told(t, app, "s1"))
		_, list := mcpserver.AskHub(t, app, "s1", mcpserver.BothKinds, mcpserver.ListTools)
		assert.Contains(t, list, `"guide"`)
	}
}
