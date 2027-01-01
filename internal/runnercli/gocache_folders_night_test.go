//go:build night

package runnercli

import (
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Builds of ten minutes run all the time, one after the other, and one runs for 25.
func TestGoCacheFolders_ALongBuild(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		perHour float64
		max     int64
	}{{16, 20 * gb}, {54, 36 * gb}} {
		t.Run(fmt.Sprintf("%v GB an hour", c.perHour), func(t *testing.T) {
			t.Parallel()
			r := newCacheRig(t)
			uses := map[string]string{} // the folder of a build
			peak := int64(0)
			for m := range 150 {
				if m%5 == 0 {
					pid := string(rune('A' + m/5%2)) // two that overlap, ten minutes each
					uses[pid] = r.current()
					r.build(map[string]string{"A": "30", "B": "31"}[pid], r.now, "")
				}
				switch m % 50 {
				case 0:
					uses["long"] = r.current()
					r.build("40", r.now, "")
				case 25:
					delete(r.ps, "40")
					delete(uses, "long")
				}
				for _, folder := range uses {
					r.write(folder, int64(c.perHour/60/float64(len(uses))*float64(gb)), 0)
				}
				disk := r.onDisk()
				l := r.step(time.Minute)
				require.InDelta(t, disk, l.peak, 1<<20, "what was there before anything went")
				peak = max(peak, disk)
				for pid, folder := range uses {
					require.DirExists(t, folder, "%s at minute %d", pid, m)
				}
			}
			t.Logf("%v GB an hour: peak %.1f GB", c.perHour, float64(peak)/float64(gb))
			assert.LessOrEqual(t, peak, c.max)
			clear(r.ps)
			r.step(time.Minute)
			assert.Less(t, r.step(time.Minute).total, 14*gb, "nothing stays behind")
		})
	}
}
