package temporal

import (
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
)

func TestScan_ARenameIntoGo(t *testing.T) {
	r := newRig(t)
	renamed := func(blob string) []secscan.File { return []secscan.File{{Path: "a.go", Was: "a.txt", Blob: blob}} }
	r.push(shop, "b", "x")
	r.git.commits[sha("b")].Files = renamed("1")
	r.text("1", "x\n"+starts, 2, errors.New("bad gateway"))
	r.reading("a", "b", "b")
	assert.Equal(t, []string{"b exec a.go"}, r.found(), "nobody added the line, but now it is Go code")

	r.merge("c", renamed("2"), []secscan.File{adds("a.go", 1, "x", starts)})
	r.text("2", "", 100, secscan.ErrUnreadable)
	r.lists(shop, "b", "c", "c")
	r.stands(shop, "c", true, nil)
	before := r.on("b", "x")
	r.step(before)
	r.takesFindings()
	r.ends() // the file is not given: no move
	res := r.scan()
	require.Len(t, res.Problems, 1)
	assert.Contains(t, res.Problems[0].Why, "renames a file that GitHub does not give")
	assert.True(t, r.passable(before, 0))

	r.text("2", "x\n"+starts, 0, nil)
	r.reading("b", "c", "c")
	assert.Equal(t, []string{"c exec a.go"}, r.found())
}
