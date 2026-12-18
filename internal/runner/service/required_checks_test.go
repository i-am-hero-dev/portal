package service

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestParseRequiredChecks(t *testing.T) {
	got, err := ParseRequiredChecks(" test, lint ,,test,build / e2e ")
	require.NoError(t, err)
	require.Equal(t, []string{"test", "lint", "build / e2e"}, got)

	got, err = ParseRequiredChecks("")
	require.NoError(t, err)
	require.Empty(t, got)

	for name, raw := range map[string]string{
		"too long": strings.Repeat("x", 101),
		"control":  "a\x1bb",
		"too many": "c1,c2,c3,c4,c5,c6,c7,c8,c9,c10," + "b1,b2,b3,b4,b5,b6,b7,b8,b9,b10,b11",
	} {
		_, err = ParseRequiredChecks(raw)
		require.Error(t, err, name)
	}
}
