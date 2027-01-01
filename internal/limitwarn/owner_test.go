package limitwarn

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/claudelimits"
)

// In a shared tenant the warning is about the login of the machine's owner, so
// it goes to them and not to the tenant's owner.
func TestSweep_WarnsTheMachinesOwner(t *testing.T) {
	reset := t0.Add(7 * 24 * time.Hour)
	s, fp := newSvc(t, map[string][]claudelimits.Sample{"work": burn(60.0/72, reset)}, t0.Add(72*time.Hour))
	s.All.(fakeRunners).rs[0].OwnerID = "bob"
	n, err := s.Sweep(context.Background())
	require.NoError(t, err)
	require.Equal(t, 1, n)
	require.Equal(t, []string{"bob"}, fp.to)
}
