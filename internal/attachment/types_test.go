package attachment

import (
	"bytes"
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func TestClassify(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n" + strings.Repeat("\x00", 16))
	pdf := []byte("%PDF-1.7\n1 0 obj\n")
	zip := []byte("PK\x03\x04" + strings.Repeat("\x00", 26))
	cases := []struct {
		name string
		data []byte
		ct   string
		kind Kind
	}{
		{"shot.png", png, "image/png", KindImage},
		{"notes.md", []byte("# Plan\n\n- [x] done\n"), "text/markdown; charset=utf-8", KindText},
		{"NOTES.MD", []byte("hi"), "text/markdown; charset=utf-8", KindText},
		{"log.txt", []byte("line"), "text/plain; charset=utf-8", KindText},
		{"data.csv", []byte("a,b\n1,2"), "text/csv; charset=utf-8", KindText},
		{"spec.pdf", pdf, "application/pdf", KindDoc},
		{"brief.docx", zip, "application/vnd.openxmlformats-officedocument.wordprocessingml.document", KindDoc},
		// HERO-310: HTML is kept, but only as a download (never text/html).
		{"deck.html", []byte("<html><script>alert(1)</script></html>"), "application/octet-stream", KindDoc},
		{"DECK.HTM", []byte("<p>hi</p>"), "application/octet-stream", KindDoc},
		// A material pack: zip is a download-only document.
		{"pack.zip", zip, "application/zip", KindDoc},
		{"PACK.ZIP", zip, "application/zip", KindDoc},
	}
	for _, c := range cases {
		ct, _, err := classify(c.name, c.data)
		require.NoError(t, err, c.name)
		assert.Equal(t, c.ct, ct, c.name)
		assert.Equal(t, c.kind, KindOf(ct), c.name)
	}

	refused := []struct {
		name string
		data []byte
	}{
		{"binary.html", []byte("MZ\x90\x00\x03\x00binary")},
		{"icon.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"><script>alert(1)</script></svg>`)},
		{"evil.md", []byte("MZ\x90\x00\x03\x00binary")},
		{"photo.zip", []byte("not a zip")},
		{"pack.rar", zip},
		{"fake.docx", []byte("not a zip")},
		{"bad-utf8.txt", []byte{0xff, 0xfe, 0x41}},
		{"run.sh", []byte("#!/bin/sh\nrm -rf /")},
	}
	for _, c := range refused {
		_, _, err := classify(c.name, c.data)
		assert.ErrorIs(t, err, ErrType, c.name)
	}
}

// Agent-written Markdown must never come out as live markup.
func TestPreview_EscapesPayloads(t *testing.T) {
	payload := "<img src=x onerror=alert(1)>\n\n<script>alert(2)</script>\n\n[x](javascript:alert(3))\n\n[ok](https://example.com)"
	render := func(ct string) string {
		var buf bytes.Buffer
		require.NoError(t, previewHTML(&Attachment{ContentType: ct}, []byte(payload)).Render(context.Background(), &buf))
		return buf.String()
	}
	for _, ct := range []string{"text/markdown; charset=utf-8", "text/plain; charset=utf-8"} {
		out := render(ct)
		assert.NotContains(t, out, "<img", ct)
		assert.NotContains(t, out, "<script", ct)
		assert.NotContains(t, out, `href="javascript:`, ct)
	}
	assert.Contains(t, render("text/markdown; charset=utf-8"), `href="https://example.com"`, "safe links stay clickable")
}

func TestAdd_TextStoredAndReadBack(t *testing.T) {
	s := newSvc(t)
	task := bson.NewObjectID()
	a, err := s.Add(ctxFor("A"), task, "plan.md", []byte("# Plan"))
	require.NoError(t, err)
	assert.Equal(t, KindText, a.Kind())
	assert.Equal(t, "MD", a.Label())
	got, err := s.Get(ctxFor("A"), a.ID.Hex())
	require.NoError(t, err)
	data, err := s.Bytes(ctxFor("A"), got)
	require.NoError(t, err)
	assert.Equal(t, "# Plan", string(data))
}
