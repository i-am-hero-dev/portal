package secretmark

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

const planted = "planted-key-4711" // invented

func TestMask(t *testing.T) {
	marks, err := New(planted, "", "short", "second&value<1>")
	require.NoError(t, err)
	require.Len(t, marks, 2, "empty and short values are not marked")
	for in, want := range map[string]string{
		"":                               "",
		"nothing here":                   "nothing here",
		planted:                          Masked,
		"a " + planted + " b":            "a " + Masked + " b",
		"url?k=" + planted + "&x=1":      "url?k=" + Masked + "&x=1",
		planted + planted:                Masked + Masked,
		"é" + planted + "é":              "é" + Masked + "é",
		planted[:len(planted)-1]:         planted[:len(planted)-1],
		"x second&value<1> " + planted:   "x " + Masked + " " + Masked,
		strings.Repeat("p", 9) + planted: strings.Repeat("p", 9) + Masked,
	} {
		require.Equal(t, want, Mask(in, marks), in)
	}
	raw, err := json.Marshal(marks)
	require.NoError(t, err)
	require.NotContains(t, string(raw), planted)
}

func TestMaskJSON(t *testing.T) {
	marks, err := New(planted, "second&value<1>")
	require.NoError(t, err)
	got, err := MaskJSON([]byte(`{"n":12345678901234567,"a":"\u0070lanted-key-4711","b":["second\u0026value\u003c1\u003e"]}`), marks)
	require.NoError(t, err)
	require.JSONEq(t, `{"n":12345678901234567,"a":"[REDACTED]","b":["[REDACTED]"]}`, string(got))
	require.Contains(t, string(got), "12345678901234567", "large numbers survive")
	_, err = MaskJSON([]byte("{"), marks)
	require.Error(t, err)
}

// Marks stored before the cheap test existed still mask.
func TestMask_OldMarks(t *testing.T) {
	marks, err := New(planted)
	require.NoError(t, err)
	marks[0].Base, marks[0].Check = 0, 0
	require.Equal(t, "a "+Masked, Mask("a "+planted, marks))
	more, err := Extend(marks, planted, "another-key-0815")
	require.NoError(t, err)
	require.Len(t, more, 2, "a marked value is not marked again")
	require.Equal(t, Masked+" "+Masked, Mask(planted+" another-key-0815", more))
}

func TestExtend_OneBaseAndNoRepeats(t *testing.T) {
	marks, err := New(planted, "first-token-0001")
	require.NoError(t, err)
	for _, next := range []string{"first-token-0002", "first-token-0003"} {
		marks, err = Extend(marks, next, planted)
		require.NoError(t, err)
	}
	require.Len(t, marks, 4)
	for i := range marks {
		require.Equal(t, marks[0].Base, marks[i].Base)
	}
	require.Equal(t, Masked+"/"+Masked+Masked+"/"+Masked, Mask("first-token-0001/first-token-0002first-token-0003/"+planted, marks))
}

// Every position of a value in a long word is found, whatever surrounds it.
func TestMask_AnyPosition(t *testing.T) {
	marks, err := New(planted, strings.Repeat("k", 40))
	require.NoError(t, err)
	for i := range 200 {
		head, tail := strings.Repeat("Ab3_", 50)[:i], strings.Repeat("z9-", 50)[:i/2]
		require.Equal(t, head+Masked+tail, Mask(head+planted+tail, marks))
	}
}

// 32 KB without a break: the worst case. The time must not follow the number
// of retries, each of which adds a mark.
func BenchmarkMaskOneLongWord(b *testing.B) {
	for _, retries := range []int{0, 3, 100} {
		b.Run(fmt.Sprint(retries), func(b *testing.B) {
			marks, err := New(planted, strings.Repeat("k", 100))
			require.NoError(b, err)
			for i := range retries {
				marks, err = Extend(marks, fmt.Sprintf("%0100d", i))
				require.NoError(b, err)
			}
			s := strings.Repeat("Ab3_", 8<<10)
			for b.Loop() {
				Mask(s, marks)
			}
		})
	}
}
