package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestSwapUsedGB_ParsesSysctl(t *testing.T) {
	gb, err := swapUsedGB("total = 9216.00M  used = 8192.00M  free = 1024.00M  (encrypted)\n")
	require.NoError(t, err)
	require.InDelta(t, 8.0, gb, 0.001)

	gb, err = swapUsedGB("total = 0.00M  used = 0.00M  free = 0.00M  (encrypted)")
	require.NoError(t, err)
	require.Zero(t, gb)

	_, err = swapUsedGB("garbage")
	require.Error(t, err)
}
