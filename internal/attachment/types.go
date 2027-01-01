// Package attachment — types.go decides what a file is. Three kinds:
// images (shown as thumbnails), text (Markdown, plain text, CSV, JSON,
// YAML: previewed on the task page, links clickable) and documents (PDF,
// Office, zip archives: download only). HTML pages (reports, presentations) are kept as
// documents too, stored as application/octet-stream so every path serves
// them as a download and a browser never renders them on our origin
// (HERO-310). A zip is kept as application/zip and served as a
// download; the server never unpacks or previews it. Anything else — SVG,
// scripts, other archives, executables — is refused, because it could run in the browser or hide something we would
// serve on our domain.
package attachment

import (
	"net/http"
	"path"
	"strings"
	"unicode/utf8"
)

// Kind groups content types by how the task page shows them.
type Kind string

// Kinds.
const (
	KindImage Kind = "image"
	KindText  Kind = "text"
	KindDoc   Kind = "doc"
)

// images are sniffed from the bytes. SVG is not here on purpose: it can
// carry script.
var images = map[string]string{
	"image/png": ".png", "image/jpeg": ".jpg", "image/webp": ".webp", "image/gif": ".gif",
}

// textTypes maps a file extension to the type text files are stored as.
// Text is recognised by extension plus a check that the bytes are UTF-8
// without NUL bytes, so a binary renamed to .md is refused.
var textTypes = map[string]string{
	".md": "text/markdown; charset=utf-8", ".markdown": "text/markdown; charset=utf-8",
	".txt": "text/plain; charset=utf-8", ".log": "text/plain; charset=utf-8",
	".csv": "text/csv; charset=utf-8", ".json": "application/json",
	".yaml": "text/yaml; charset=utf-8", ".yml": "text/yaml; charset=utf-8",
}

// htmlExts are accepted as download-only documents. The stored type is
// deliberately not text/html: with octet-stream, even a response that
// forgot Content-Disposition makes the browser save the file, not run it.
var htmlExts = map[string]bool{".html": true, ".htm": true}

// htmlStoredType is the content type HTML attachments are stored and served as.
const htmlStoredType = "application/octet-stream"

// officeTypes are zip containers; the sniffer only says "zip", so the
// extension picks the type.
var officeTypes = map[string]string{
	".docx": "application/vnd.openxmlformats-officedocument.wordprocessingml.document",
	".xlsx": "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet",
	".pptx": "application/vnd.openxmlformats-officedocument.presentationml.presentation",
	".odt":  "application/vnd.oasis.opendocument.text",
	".ods":  "application/vnd.oasis.opendocument.spreadsheet",
}

// zipExt is the only archive format accepted. The bytes must really be a
// zip (the sniffer checks the PK\x03\x04 signature), so a renamed
// binary is refused.
const zipExt = ".zip"

// zipStoredType is the type zip archives are stored and served as. It is
// harmless to serve: handler.go sends every non-image with
// Content-Disposition: attachment, nosniff and a sandbox CSP.
const zipStoredType = "application/zip"

// classify returns the stored content type and file extension, or ErrType.
func classify(name string, data []byte) (contentType, ext string, err error) {
	sniffed := http.DetectContentType(data)
	if imgExt, ok := images[sniffed]; ok {
		return sniffed, imgExt, nil
	}
	ext = strings.ToLower(path.Ext(strings.TrimSpace(name)))
	if ct, ok := textTypes[ext]; ok && isText(data) {
		return ct, ext, nil
	}
	if sniffed == "application/pdf" {
		return sniffed, ".pdf", nil
	}
	if ct, ok := officeTypes[ext]; ok && sniffed == "application/zip" {
		return ct, ext, nil
	}
	if ext == zipExt && sniffed == "application/zip" {
		return zipStoredType, ext, nil
	}
	if htmlExts[ext] && isText(data) {
		return htmlStoredType, ext, nil
	}
	return "", "", ErrType
}

// isText: valid UTF-8 and no NUL byte.
func isText(data []byte) bool {
	return utf8.Valid(data) && !strings.ContainsRune(string(data), 0)
}

// KindOf tells how a stored content type is shown.
func KindOf(contentType string) Kind {
	if _, ok := images[contentType]; ok {
		return KindImage
	}
	for _, ct := range textTypes {
		if ct == contentType {
			return KindText
		}
	}
	return KindDoc
}

// Label is the short type badge shown next to a file (MD, PDF, DOCX…).
func (a *Attachment) Label() string {
	ext := strings.TrimPrefix(strings.ToLower(path.Ext(a.Name)), ".")
	if ext == "" {
		return "FILE"
	}
	return strings.ToUpper(ext)
}

// Kind tells how the attachment is shown.
func (a *Attachment) Kind() Kind { return KindOf(a.ContentType) }
