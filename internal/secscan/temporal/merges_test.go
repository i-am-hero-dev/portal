package temporal

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/logmask"
)

// reading is a scan of shop from one commit to another, all of which can be read.
func (r *rig) reading(from, to string, commits ...string) *model.Result {
	r.t.Helper()
	r.lists(shop, from, to, commits...)
	r.step(r.on(from, "x"))
	r.takesFindings()
	r.moves(shop, from, to)
	r.ends()
	return r.scan()
}

func TestScan_AMergeDoesNotRepeatItsCommits(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", starts)
	r.merge("c", []secscan.File{adds("b.go", 9, starts), adds("c.go", 1, starts)}, []secscan.File{adds("c.go", 1, starts)})
	res := r.reading("a", "c", "b", "c")
	assert.Equal(t, []string{"b exec b.go", "c exec c.go"}, r.found(), "only what the merge itself brought")
	assert.Equal(t, 2, res.Found)
}

func TestScan_AMergeWithAFindingOfItsOwn(t *testing.T) {
	r := newRig(t)
	r.push(shop, "b", `exec.Command(one)`)
	r.merge("c", []secscan.File{adds("b.go", 1, `  exec.Command(one)`, `exec.Command(two)`)}, []secscan.File{adds("b.go", 2, `exec.Command(two)`)})
	r.reading("a", "c", "b", "c")
	assert.Equal(t, []string{"b exec b.go", "c exec b.go"}, r.found(), "one is repeated, the other is new")
}

// Both secrets look the same once they are hidden.
func TestScan_AMergeWithAnotherSecretInTheSameFile(t *testing.T) {
	r := newRig(t)
	token := logmask.ShapeSamples()[3]
	r.push(shop, "b", token)
	r.merge("c", []secscan.File{adds("b.go", 1, token, token+"x")}, []secscan.File{adds("b.go", 2, token+"x")})
	r.reading("a", "c", "b", "c")
	assert.Equal(t, []string{"b secret b.go", "c secret b.go"}, r.found())
}

// It was found once and deleted, so neither parent has it any more.
func TestScan_AMergeRestoresALine(t *testing.T) {
	r := newRig(t)
	token := logmask.ShapeSamples()[3]
	r.push(shop, "b", token)
	r.push(shop, "c", "x")
	r.reading("a", "c", "b", "c")
	assert.Equal(t, []string{"b secret b.go"}, r.found())

	back := []secscan.File{adds("b.go", 1, token)}
	r.merge("d", back, back)
	r.reading("c", "d", "d")
	assert.Equal(t, []string{"d secret b.go"}, r.found())
}

func TestScan_AMergeAddsACopy(t *testing.T) {
	r := newRig(t)
	token := logmask.ShapeSamples()[3]
	r.push(shop, "b", token)
	r.merge("c", []secscan.File{adds("b.go", 1, token, "x", token)}, []secscan.File{adds("b.go", 3, token)})
	r.reading("a", "c", "b", "c")
	assert.Equal(t, []string{"b secret b.go", "c secret b.go"}, r.found(), "one is carried, the copy is new")
	require.Len(t, r.findings(), 2)
	assert.Equal(t, 3, r.findings()[1].Line)
}

func TestScan_AMergeThatCannotBeCompared(t *testing.T) {
	for name, against := range map[string]*secscan.Commit{
		"not given":           nil,
		"more files":          {},
		"a part of the patch": {All: true, Files: []secscan.File{{Path: "b.go", Added: 9}}},
	} {
		r := newRig(t)
		r.push(shop, "b", starts)
		r.merge("c", []secscan.File{adds("b.go", 1, starts)}, nil)
		if against == nil {
			r.against("c", nil, secscan.ErrUnreadable)
		} else {
			r.against("c", against, nil)
		}
		res := r.reading("a", "c", "b", "c")
		assert.Equal(t, []string{"b exec b.go", "c exec b.go"}, r.found(), "%s: twice is better than lost", name)
		assert.Empty(t, res.Problems, name)
	}
}
