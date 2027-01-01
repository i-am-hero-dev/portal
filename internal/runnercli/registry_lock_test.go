package runnercli

import (
	"fmt"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"
)

// Two registries on one file stand for serve and `iamhero rm`:
// with the file lock no write is lost (HERO-168 review).
func TestRegistry_TwoWritersLoseNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := NewRegistry(dir), NewRegistry(dir)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := a
			if i%2 == 1 {
				r = b
			}
			require.NoError(t, r.Put(&Folder{Path: fmt.Sprintf("/runs/HERO-%d/x", i), TaskKey: fmt.Sprintf("HERO-%d", i)}))
		}()
	}
	wg.Wait()
	fs, err := a.List()
	require.NoError(t, err)
	require.Len(t, fs, 40)
}
