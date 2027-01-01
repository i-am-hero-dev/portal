package repofile

import (
	"bytes"
	"net/http"
	"path"
	"slices"
	"strings"
	"unicode/utf8"
)

// pictures are recognised from the bytes, not from the name.
var pictures = []string{"image/png", "image/jpeg", "image/webp", "image/gif"}

const (
	typeSVG      = "image/svg+xml"
	typeMarkdown = "text/markdown; charset=utf-8"
	// typeOther makes a browser save the file, whatever it is.
	typeOther = "application/octet-stream"
)

// classify says how a file is shown and with which type it is served. Only the
// types named here ever reach a browser as something other than a download.
func classify(name string, data []byte) (kind Kind, contentType string) {
	if sniffed := http.DetectContentType(data); slices.Contains(pictures, sniffed) {
		return KindImage, sniffed
	}
	text := utf8.Valid(data) && !bytes.ContainsRune(data, 0)
	switch ext := strings.ToLower(path.Ext(name)); {
	case ext == ".svg" && text && bytes.Contains(data, []byte("<svg")):
		return KindImage, typeSVG
	case (ext == ".md" || ext == ".markdown") && text:
		return KindMarkdown, typeMarkdown
	}
	return KindOther, typeOther
}
