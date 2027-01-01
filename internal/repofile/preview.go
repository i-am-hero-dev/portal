package repofile

import (
	"bytes"
	"errors"
	"image"
	_ "image/gif" // the sizes of the pictures that are shown
	_ "image/jpeg"
	_ "image/png"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/markdown"
)

const (
	// maxMarkdown is how much of a document is rendered, and maxHTML bounds the
	// result: 64 KB of code becomes about 900 KB.
	maxMarkdown = 64 << 10
	maxHTML     = 1 << 20
	// minMarkdown: a document of which not even this much fits has no preview.
	minMarkdown = 1 << 10
)

// render turns the start of a document into HTML, once, in the waiter: a page
// only sends what is stored. shown is how many bytes of it that is, less than all
// when the document or its HTML is too long. What it links to relative to itself
// is on GitHub, at the same commit.
func render(f *File, source string) (html string, shown int, err error) {
	for most := maxMarkdown; ; most /= 2 {
		part := start(source, most)
		out, err := markdown.RenderToHTML(part, markdown.ForFile(maxHTML, func(dest string) (string, bool) { return onGitHub(f, dest) }))
		if !errors.Is(err, markdown.ErrTooLong) || most <= minMarkdown {
			return string(out), len(part), err
		}
	}
}

// start is the whole lines within the first most bytes of a text, or whole
// characters of a line that is longer.
func start(text string, most int) string {
	if len(text) <= most {
		return text
	}
	if i := strings.LastIndexByte(text[:most], '\n'); i >= 0 {
		return text[:i+1]
	}
	for !utf8.RuneStart(text[most]) {
		most--
	}
	return text[:most]
}

// describe decides how a file is shown and prepares all that a page needs of it.
func describe(f model.RepoFile, got *Read) (*File, error) {
	kind, contentType := classify(f.Path, got.Data)
	file := &File{Repo: f.Repo, Path: f.Path, SHA: got.SHA, Blob: got.Blob, Size: len(got.Data), Kind: kind, ContentType: contentType}
	switch kind {
	case KindImage:
		file.Width, file.Height = shownSize(contentType, got.Data)
	case KindMarkdown:
		html, shown, err := render(file, string(got.Data))
		if errors.Is(err, markdown.ErrTooLong) {
			file.Kind = KindOther // a link to GitHub
			break
		}
		if err != nil {
			return nil, err
		}
		file.HTML = html
		if shown < len(got.Data) {
			file.Shown = shown
		}
	case KindOther:
	}
	return file, nil
}

// onGitHub is the address of the file itself.
func (f *File) onGitHub() string { return model.RepoFile{Repo: f.Repo, SHA: f.SHA, Path: f.Path}.URL() }

// kilobytes writes a size for people, in tenths, so that a document just over
// the limit does not read as "64 KB of 64 KB".
func kilobytes(n int) string { return strconv.FormatFloat(float64(n)/1024, 'f', 1, 64) + " KB" }

// onGitHub resolves a relative address like GitHub does: "/" is the root of the
// repo. False: the address is whole, or not one.
func onGitHub(f *File, dest string) (string, bool) {
	u, err := url.Parse(dest)
	if err != nil || u.IsAbs() || u.Host != "" {
		return "", false
	}
	to := f.Path
	if u.Path != "" {
		to = u.Path
		if !strings.HasPrefix(to, "/") {
			to = path.Join("/", path.Dir(f.Path), to)
		}
		to = strings.TrimPrefix(path.Clean(to), "/")
	}
	if to == "" {
		return "https://github.com/" + f.Repo + "/tree/" + f.SHA, true
	}
	out := model.RepoFile{Repo: f.Repo, SHA: f.SHA, Path: to}.URL()
	if u.Fragment != "" {
		out += "#" + u.EscapedFragment()
	}
	return out, true
}

// maxShown is the height a picture gets on the task page, in pixels.
const maxShown = 420

var (
	svgTag  = regexp.MustCompile(`(?s)<svg\b[^>]*>`)
	svgSize = regexp.MustCompile(`\s(width|height)\s*=\s*["']\s*([0-9.]+)(?:px)?\s*["']`)
	svgBox  = regexp.MustCompile(`\sviewBox\s*=\s*["']\s*[-0-9.]+[\s,]+[-0-9.]+[\s,]+([0-9.]+)[\s,]+([0-9.]+)`)
)

// shownSize is the size a picture is shown in, so the page keeps its place
// before the bytes come. 0, 0: not known, the browser finds it out.
func shownSize(contentType string, data []byte) (width, height int) {
	var w, h float64
	if contentType == typeSVG {
		w, h = svgDims(svgTag.Find(data))
	} else if c, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil { // WebP has no decoder here
		w, h = float64(c.Width), float64(c.Height)
	}
	if !(w >= 1 && h >= 1 && w <= 1e6 && h <= 1e6) {
		return 0, 0
	}
	if h > maxShown {
		w, h = w*maxShown/h, maxShown
	}
	return max(int(w), 1), max(int(h), 1)
}

func svgDims(tag []byte) (w, h float64) {
	for _, m := range svgSize.FindAllSubmatch(tag, -1) {
		n, err := strconv.ParseFloat(string(m[2]), 64)
		if err != nil {
			return 0, 0
		}
		if string(m[1]) == "width" {
			w = n
		} else {
			h = n
		}
	}
	if w > 0 && h > 0 {
		return w, h
	}
	m := svgBox.FindSubmatch(tag)
	if m == nil {
		return 0, 0
	}
	w, errW := strconv.ParseFloat(string(m[1]), 64)
	h, errH := strconv.ParseFloat(string(m[2]), 64)
	if errW != nil || errH != nil {
		return 0, 0
	}
	return w, h
}
