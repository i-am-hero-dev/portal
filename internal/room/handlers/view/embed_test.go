package view_test

import (
	"net/http/httptest"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/dockertool"
)

// The room panel embedded in the task page raises room-shown-KEY only when
// the log was rendered: the task page marks its room tab seen on that event,
// so a log that failed to load keeps the owner's unread count.
func TestRoomHandler_EmbedRaisesRoomShownOnlyOnSuccess(t *testing.T) {
	get := func(rooms *fakeRooms, query string) (int, string) {
		t.Helper()
		resp, err := newApp(rooms).Test(httptest.NewRequest("GET", "/tasks/"+taskID.Hex()+"/room"+query, nil), dockertool.RequestLimit)
		require.NoError(t, err)
		defer resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("HX-Trigger")
	}
	code, trig := get(&fakeRooms{}, "?embed=1")
	require.Equal(t, 200, code)
	assert.Equal(t, "room-shown-HERO-7", trig)

	_, trig = get(&fakeRooms{}, "")
	assert.Empty(t, trig, "the project-style panel marks nothing")

	code, trig = get(&fakeRooms{hidden: "HERO-7"}, "?embed=1")
	assert.Equal(t, 404, code)
	assert.Empty(t, trig, "a failed log raises nothing")

	// The live refresh of the embedded log raises it too (lines read while
	// the tab is open count as seen); a failed refresh does not.
	resp, err := newApp(&fakeRooms{}).Test(httptest.NewRequest("GET", "/tasks/"+taskID.Hex()+"/room/log?embed=1", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp.Body.Close()
	assert.Equal(t, 200, resp.StatusCode)
	assert.Equal(t, "room-shown-HERO-7", resp.Header.Get("HX-Trigger"))
	resp2, err := newApp(&fakeRooms{hidden: "HERO-7"}).Test(httptest.NewRequest("GET", "/tasks/"+taskID.Hex()+"/room/log?embed=1", nil), dockertool.RequestLimit)
	require.NoError(t, err)
	defer resp2.Body.Close()
	assert.Empty(t, resp2.Header.Get("HX-Trigger"))
}

// Embedded, the panel's live refresh and post keep embed=1, so they keep
// the tab's look and raise room-shown; the project panel's do not.
func TestRoomHandler_EmbedKeepsEmbedInURLs(t *testing.T) {
	app := newApp(&fakeRooms{})
	_, body := do(t, app, "GET", "/tasks/"+taskID.Hex()+"/room?embed=1", "", true)
	assert.Contains(t, body, `hx-get="/tasks/`+taskID.Hex()+`/room/log?embed=1"`)
	assert.Contains(t, body, `hx-post="/tasks/`+taskID.Hex()+`/room/post?embed=1"`)
	_, body = do(t, app, "GET", "/projects/"+projectID.Hex()+"/room", "", true)
	assert.Contains(t, body, `/room/log"`)
	assert.NotContains(t, body, "embed=1")
}
