package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// A session a person took out is not picked up again, also by a try that was waiting;
// choosing it again forgets that.
func TestPickUp_NotOneThatWasTakenOut(t *testing.T) {
	w := newWorld(t)
	w.on()
	w.set.Sessions = []string{"s1", "s2"}
	w.save(worldInput()) // s2 is taken out
	w.set = w.saved().set
	assert.Equal(t, []string{"s2"}, w.set.TakenOut)

	saves := len(w.wrote.saves)
	require.NoError(t, w.svc.PickUp(w.ctx, w.project, "s2"))
	assert.Len(t, w.wrote.saves, saves)

	in := worldInput()
	in.Sessions = []string{"s1", "s2"}
	w.save(in)
	assert.Empty(t, w.saved().set.TakenOut)
}
