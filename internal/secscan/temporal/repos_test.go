package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// Every repo is pinned before the first is read.
func TestScan_APushToAnotherRepoMeanwhile(t *testing.T) {
	for name, known := range map[string]bool{"read before": true, "new": false} {
		r := newRig(t)
		stored := "x"
		if !known {
			stored = ""
		}
		r.push(shop, "b", starts)
		r.git.commit(shop, "b", r.git.commits[sha("b")], nil, func() { r.push(site, "y", starts) })
		r.lists(shop, "a", "b", "b")
		r.lists(site, "x", "y", "y")
		r.step(r.on("a", stored))
		r.takesFindings()
		r.moves(shop, "a", "b")
		if !known {
			r.moves(site, "", "x")
		}
		r.ends()
		r.scan()
		assert.Equal(t, []string{"b exec b.go"}, r.found(), name)

		r.step(r.on("b", "x"))
		r.takesFindings()
		r.moves(site, "x", "y")
		r.ends()
		r.scan()
		assert.Equal(t, []string{"y exec y.go"}, r.found(), name)
	}
}
