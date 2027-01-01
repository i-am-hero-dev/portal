package sessionrelay

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// An active thread whose running turn cannot be listed is not written to,
// by a session or the owner: turn/start would open a second turn in a busy
// thread and turn/steer has no turn to name. The message goes back to the
// queue.
func TestCodex_ActiveThreadWithoutTurnIDIsNotWritten(t *testing.T) {
	for _, from := range []string{"A", ""} {
		fc, sock := newFakeCodex(t, map[string]string{"t-busy": "active"})
		fc.refuse["thread/turns/list"] = true
		h := newReplyHub(t, []Leased{{ID: "m1", SessionID: "codex-t-busy", Text: "hi", FromSession: from}})
		r := relayFor(t, h, sock)
		require.NoError(t, r.Once(context.Background()))

		h.mu.Lock()
		assert.Equal(t, []Result{{"m1", Failed}}, h.settled, "sender %q", from)
		h.mu.Unlock()
		fc.mu.Lock()
		assert.Empty(t, fc.texts, "no turn/start or turn/steer for sender %q", from)
		fc.mu.Unlock()
	}
}
