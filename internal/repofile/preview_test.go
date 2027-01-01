package repofile

import (
	"bytes"
	"image"
	"image/png"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const sha = "0123456789abcdef0123456789abcdef01234567"

func TestOnGitHub(t *testing.T) {
	f := &File{Repo: "acme/app", SHA: sha, Path: "docs/a/plan.md"}
	blob := "https://github.com/acme/app/blob/" + sha + "/"
	for in, want := range map[string]string{
		"other.md":           blob + "docs/a/other.md",
		"../img/b%20c.png":   blob + "docs/img/b%20c.png",
		"/README.md#start":   blob + "README.md#start",
		"#build":             blob + "docs/a/plan.md#build",
		"../../../../../etc": blob + "etc",
		"/":                  "https://github.com/acme/app/tree/" + sha,
	} {
		got, ok := onGitHub(f, in)
		assert.True(t, ok, in)
		assert.Equal(t, want, got, in)
	}
	for _, whole := range []string{"https://example.com/a", "//example.com/a", "mailto:a@example.com", "javascript:alert(1)"} {
		_, ok := onGitHub(f, whole)
		assert.False(t, ok, whole)
	}
}

func TestShownSize(t *testing.T) {
	var b bytes.Buffer
	require.NoError(t, png.Encode(&b, image.NewGray(image.Rect(0, 0, 100, 840))))
	for name, c := range map[string]struct {
		typ, data string
		w, h      int
	}{
		"png, too high":    {"image/png", b.String(), 50, 420},
		"broken":           {"image/png", "x", 0, 0},
		"svg":              {typeSVG, `<svg width="300px" height='120' viewBox="0 0 1 1"><rect width="9"/></svg>`, 300, 120},
		"svg with a box":   {typeSVG, `<svg viewBox="0 0 1400 700" width="100%">`, 840, 420},
		"svg with nothing": {typeSVG, `<svg><rect width="9" height="9"/></svg>`, 0, 0},
	} {
		w, h := shownSize(c.typ, []byte(c.data))
		assert.Equal(t, [2]int{c.w, c.h}, [2]int{w, h}, name)
	}
}

func TestStart(t *testing.T) {
	for _, c := range [][3]string{
		{"short", "9", "short"}, {"one\ntwo\n", "6", "one\n"}, {"one\ntwo\n", "8", "one\ntwo\n"}, {"слово", "3", "с"}, {"слово", "4", "сл"},
	} {
		n, err := strconv.Atoi(c[1])
		require.NoError(t, err)
		assert.Equal(t, c[2], start(c[0], n), c)
	}
}
