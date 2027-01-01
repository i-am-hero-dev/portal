package runnercli

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestGuarded_NoteIsOneLineOfCode(t *testing.T) {
	t.Parallel()
	g := guarded{held: []string{"infra/a\n@acme/all `x`", "b", "c", "d"}}
	require.Equal(t, "A session merges it after its review, iamhero does not: it changes `infra/a @acme/all 'x'`, `b`, `c` and 1 more", g.note())
}
