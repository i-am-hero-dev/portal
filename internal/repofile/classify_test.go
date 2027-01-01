package repofile

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestClassify(t *testing.T) {
	png := "\x89PNG\r\n\x1a\n0000"
	for _, c := range []struct {
		name, data string
		kind       Kind
		typ        string
	}{
		{"a.png", png, KindImage, "image/png"},
		{"renamed.txt", png, KindImage, "image/png"},
		{"a.svg", "<?xml version=\"1.0\"?><svg/>", KindImage, typeSVG},
		{"a.svg", "<html><script>alert(1)</script>", KindOther, typeOther},
		{"README.MD", "# hi", KindMarkdown, typeMarkdown},
		{"a.md", "a\x00b", KindOther, typeOther},
		{"a.md", string(make([]byte, 0)), KindMarkdown, typeMarkdown},
		{"long.md", strings.Repeat("x\n", 40<<10), KindMarkdown, typeMarkdown},
		{"a.html", "<html><svg></svg></html>", KindOther, typeOther},
		{"a.go", "package a", KindOther, typeOther},
	} {
		kind, typ := classify(c.name, []byte(c.data))
		assert.Equal(t, c.kind, kind, c.name)
		assert.Equal(t, c.typ, typ, c.name)
	}
}
