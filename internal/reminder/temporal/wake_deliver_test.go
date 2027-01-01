package temporal

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

// A retry after a failure in the middle finishes the rest and repeats nothing.
func TestDeliverWake_RetryTellsEverybodyOnce(t *testing.T) {
	for name, c := range map[string]struct {
		pushErr, sendErr error
		claims           []bool // what each delivery that gets so far is told about the right to push
	}{
		// The failed push gives the right back, so the retry takes it again.
		"the push failed":    {pushErr: errors.New("mongo down"), claims: []bool{true, true}},
		"the message failed": {sendErr: errors.New("mongo down"), claims: []bool{true, false}},
	} {
		t.Run(name, func(t *testing.T) {
			w := wakeRig(t)
			w.claims(c.claims...)
			if c.pushErr != nil {
				w.push.EXPECT().DeliverToUser(inTenant("acme"), "alice", wakePayload(w.task)).Return(noPush, c.pushErr).Once()
				w.store.EXPECT().ReleaseOwner(inTenant("acme"), w.r.ID).Return(nil).Once()
			}
			w.pushes() // once more would fail the test
			if c.sendErr != nil {
				w.sends("s1", c.sendErr)
			}
			w.sends("s1", nil)
			w.sends("s2", nil)

			require.Error(t, w.deliver())
			assert.Zero(t, w.disabled, "not finished")
			w.finishes()
			require.NoError(t, w.deliver())
			w.stored()
			require.NoError(t, w.deliver())
			assert.Equal(t, []string{"alice"}, w.pushed)
			assert.Len(t, w.messages, 2, "a retry keeps the id of each message")
			assert.Contains(t, w.persons, "bob", "a member's session is addressed as that member's")
			assert.Equal(t, 1, w.disabled)
		})
	}
}

// A session that closes just before the send counts as gone.
func TestDeliverWake_SessionClosedMeanwhile(t *testing.T) {
	w := wakeRig(t)
	w.claims(true)
	w.pushes()
	w.sends("s1", errx.Conflict("the session has ended"))
	w.sends("s2", nil)
	w.finishes()
	require.NoError(t, w.deliver())
	assert.Equal(t, "sent: owner on 2 devices; sessions told 1, gone 1", w.status)
}
