package attachment

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCleanName_LongNameKeepsItsType(t *testing.T) {
	got := cleanName(strings.Repeat("n", 120)+".txt", "")
	require.Len(t, got, 80)
	require.True(t, strings.HasSuffix(got, ".txt"))
	require.Len(t, cleanName("a."+strings.Repeat("n", 120), ""), 80)
}
