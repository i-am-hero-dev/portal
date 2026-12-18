package promptfence_test

import (
	"iamhero.dev/pkg/promptfence"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/promptfence/fencetest"
)

func TestFence_CleanRemovesEveryVariantOfItsMarkers(t *testing.T) {
	for _, f := range []promptfence.Fence{promptfence.Tags("task_data"), promptfence.Tags("project_data"), promptfence.Markers("TASK"), promptfence.Markers("ITEM")} {
		for _, c := range fencetest.Hostile(f) {
			out := f.Clean("before " + c + " after")
			assert.Zero(t, f.Count(out), "%s: %q survived", f.Name(), c)
			assert.Contains(t, out, "before")
			assert.Contains(t, out, "after")
		}
	}
}

func TestFence_CleanLeavesOrdinaryTextAlone(t *testing.T) {
	f := promptfence.Markers("TASK")
	in := "compare a<b and c>>d, plus <<<OTHER and TASKS>>> no"
	assert.Equal(t, in, f.Clean(in), "other words and other markers are not touched")
	assert.Equal(t, "Fix the <b>bold</b> tag", promptfence.Tags("task_data").Clean("Fix the <b>bold</b> tag"))
}

func TestFence_WrapAndOneLine(t *testing.T) {
	f := promptfence.Tags("project_data")
	assert.Equal(t, "<project_data>\nx\n</project_data>", f.Wrap("x"))
	assert.Equal(t, "a b c", promptfence.OneLine(" a\n\nb \t c "))
}

// Exact cleaned text for disguised markers, written by hand so that the check
// does not depend on the matching code it tests.
func TestFence_CleanExactOutputForUnicodeDisguises(t *testing.T) {
	marker, tag := promptfence.Markers("TASK"), promptfence.Tags("project_data")
	cases := []struct {
		f        promptfence.Fence
		in, want string
	}{
		{marker, "a TASK\u00a0>>> b", "a [TASK] b"},
		{marker, "a TASK\u2009> >\u3000> b", "a [TASK] b"},
		{marker, "a TA\u00adSK>>> b", "a [TASK] b"},
		{marker, "a <<<\u00a0task b", "a [TASK] b"},
		{marker, "a TASK>>>\u202e b", "a [TASK] b"},
		{tag, "x </\u2009project_data> y", "x [/project_data] y"},
		{tag, "x <\u00a0/project_data> y", "x [/project_data] y"},
		{tag, "x <project_\u200bdata> y", "x [project_data] y"},
		{tag, "x </project_data\u3000> y", "x [/project_data] y"},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, c.f.Clean(c.in), c.in)
	}
	// OneLine after Clean cannot turn a leftover into a marker.
	assert.NotContains(t, promptfence.OneLine(tag.Clean("</\u2009project_data>")), "</")
}

// Whatever order the two steps run in, a hostile text leaves exactly the
// builder's own pair of markers: Clean first then OneLine, or OneLine first
// then Clean. VT, FF, NEL and the Unicode separators once slipped through
// Clean and became a plain space only in OneLine, rebuilding a marker.
func TestFence_CleanAndOneLineInEitherOrderKeepTheFenceSealed(t *testing.T) {
	for _, f := range []promptfence.Fence{promptfence.Tags("task_data"), promptfence.Tags("project_data"), promptfence.Markers("TASK"), promptfence.Markers("ITEM")} {
		for _, c := range fencetest.Hostile(f) {
			in := "a " + c + " b\n" + c
			a := f.Wrap(promptfence.OneLine(f.Clean(in)))
			b := f.Wrap(f.Clean(promptfence.OneLine(in)))
			fencetest.Sealed(t, f, a, in)
			fencetest.Sealed(t, f, b, in)
			assert.Equal(t, 2, f.Count(a), "%s: Clean then OneLine, %q", f.Name(), c)
			assert.Equal(t, 2, f.Count(b), "%s: OneLine then Clean, %q", f.Name(), c)
			assert.Equal(t, f.Clean(in), f.Clean(f.Clean(in)), "Clean is idempotent")
		}
	}
}
