package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNormalizeRunScope(t *testing.T) {
	got, err := NormalizeRunScope([]RunScopeEntry{{Project: " mock "}, {Project: "MOCK", Write: true}, {Project: "HERO"}})
	require.NoError(t, err)
	assert.Equal(t, []RunScopeEntry{{Project: "MOCK", Write: true}, {Project: "HERO"}}, got)

	_, err = NormalizeRunScope([]RunScopeEntry{{Project: "../x"}})
	require.ErrorContains(t, err, "not a project key")
	_, err = NormalizeRunScope(make([]RunScopeEntry, 11))
	require.ErrorContains(t, err, "at most")
}
