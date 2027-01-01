package view_test

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/room/model"
)

// A post answers with the delivery line out of band, so the owner sees
// whether the text reached the sessions, not only that it was stored.
func TestRoomHandler_Post_ShowsDelivery(t *testing.T) {
	rooms := &fakeRooms{}
	code, body := do(t, newApp(rooms), "POST", "/tasks/"+taskID.Hex()+"/room/post", form("go"), true)
	require.Equal(t, 200, code)
		assert.Contains(t, body, `hx-swap-oob="innerHTML:#room-status"`)
	assert.Contains(t, body, "Last message: saved and sent to the 1 member session.")
	assert.NotContains(t, body, "/room/retry/", "nothing to retry")
}

// Some sessions missed it: the line says how many and offers a retry of
// that line only.
func TestRoomHandler_Post_PartialDeliveryOffersRetry(t *testing.T) {
	rooms := &fakeRooms{delivery: &model.Delivery{Members: 3, Sent: 2, Failed: 1}}
	app := newApp(rooms)
	_, body := do(t, app, "POST", "/tasks/"+taskID.Hex()+"/room/post", form("go"), true)
	assert.Contains(t, body, "Sent to 2 of 3 sessions; 1 could not be reached.")
	assert.Contains(t, body, "t-room-status-bad")
	retry := "/tasks/" + taskID.Hex() + "/room/retry/" + rooms.lines[0].ID.Hex()
	assert.Contains(t, body, `hx-post="`+retry+`"`)

	code, _ := do(t, app, "POST", retry, "", false)
	assert.Equal(t, 403, code, "a retry needs the page's htmx request too")
	code, body = do(t, app, "POST", retry, "", true)
	require.Equal(t, 200, code)
	assert.Equal(t, []string{rooms.lines[0].ID.Hex()}, rooms.retried)
	assert.Contains(t, body, "Last message: saved and sent to all 2 member sessions.")
}

// The member list could not be read: the post says nothing was sent, and the
// panel says the members are unknown instead of "no session is listening".
func TestRoomHandler_MembersUnknown(t *testing.T) {
	rooms := &fakeRooms{membersErr: errors.New("database down"), delivery: &model.Delivery{MembersUnknown: true}}
	app := newApp(rooms)
	_, body := do(t, app, "GET", "/tasks/"+taskID.Hex()+"/room", "", true)
	assert.Contains(t, body, "members could not be loaded")
	assert.NotContains(t, body, "no session is listening")

	_, body = do(t, app, "POST", "/projects/"+projectID.Hex()+"/room/post", form("go"), true)
	assert.Contains(t, body, "the member list could not be read: no session got it yet.")
	assert.Contains(t, body, "/room/retry/")
}

func TestRoomHandler_Retry_HiddenRoom(t *testing.T) {
	rooms := &fakeRooms{hidden: "HERO-7"}
	code, _ := do(t, newApp(rooms), "POST", "/tasks/"+taskID.Hex()+"/room/retry/"+taskID.Hex(), "", true)
	assert.Equal(t, 404, code)
	assert.Empty(t, rooms.retried)
}

// In the task page's room tab the panel has no card of its own and no note.
func TestRoomHandler_Embed(t *testing.T) {
	app := newApp(&fakeRooms{})
	_, body := do(t, app, "GET", "/tasks/"+taskID.Hex()+"/room?embed=1", "", true)
	assert.Contains(t, body, `<div id="room-panel"`)
	assert.NotContains(t, body, "t-panel mt-3")
	assert.NotContains(t, body, "t-note")
	assert.Contains(t, body, `<h2 id="room-h" class="sr-only">`, "the tab already names the room")
	_, body = do(t, app, "GET", "/tasks/"+taskID.Hex()+"/room", "", true)
	assert.Contains(t, body, `<section id="room-panel" class="t-panel mt-3"`)
}
