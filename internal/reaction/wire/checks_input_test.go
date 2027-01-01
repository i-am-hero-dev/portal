package wire

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/errx"
)

// A bad task id is refused before the lock: nothing is read or stored.
func TestChecks_AnInvalidTaskID(t *testing.T) {
	c := &Checks{Turns: turnFirst(func() error {
		t.Error("the lock was asked for")
		return nil
	})}

	_, err := c.CreateReview(t.Context(), "nonsense", shouldBack())

	var e *errx.Error
	require.ErrorAs(t, err, &e)
	assert.Equal(t, errx.KindValidation, e.Kind())
}
