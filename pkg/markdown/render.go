// Package markdown provides safe HTML rendering for markdown content.
// Uses goldmark with GFM extensions and syntax highlighting for code blocks.
// All links open in new tabs with noopener/noreferrer for safety.
package markdown

import (
	"bytes"
	"fmt"
	"html/template"
	"strings"

	chromahtml "github.com/alecthomas/chroma/v2/formatters/html"
	"github.com/yuin/goldmark"
	highlighting "github.com/yuin/goldmark-highlighting/v2"
	"github.com/yuin/goldmark/extension"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/renderer"
	"github.com/yuin/goldmark/util"
)

// md is the shared goldmark instance configured with GFM, syntax highlighting,
// and external link rendering. Uses CSS classes (not inline styles) to support
// dark/light theme switching via chroma CSS already present in app.css.
var md = goldmark.New(
	goldmark.WithExtensions(
		extension.GFM,
		highlighting.NewHighlighting(
			highlighting.WithStyle("monokai"),
			highlighting.WithFormatOptions(chromahtml.WithClasses(true)),
		),
	),
	// SECURITY: html.WithUnsafe() is intentionally NOT set here.
	// Goldmark defaults to safe mode (strips raw HTML tags like <script>).
	// Adding html.WithUnsafe() would ENABLE raw HTML and break XSS prevention.
	goldmark.WithParserOptions(
		// Task keys ("HERO-12") link to the task (taskkey.go).
		parser.WithInlineParsers(
			util.Prioritized(&taskKeyParser{}, 900),
			util.Prioritized(markParser{}, 500), // ==highlight== (mark.go)
		),
	),
	goldmark.WithRendererOptions(
		renderer.WithNodeRenderers(
			util.Prioritized(&externalLinkRenderer{}, 500),
			util.Prioritized(&taskKeyRenderer{}, 500),
			util.Prioritized(markRenderer{}, 500),
		),
	),
)

// RenderToHTML converts markdown source to sanitized HTML with syntax-highlighted
// code blocks. Empty or whitespace-only input returns empty string without error.
// Raw HTML in the source is dropped (goldmark safe mode) and dangerous link
// schemes are removed by externalLinkRenderer. No regex post-processing runs
// over the output: rewriting rendered HTML can break attributes (the old
// file-path linker did, and it pointed at the removed knowledge graph).
func RenderToHTML(source string) (template.HTML, error) {
	if strings.TrimSpace(source) == "" {
		return "", nil
	}

	var buf bytes.Buffer
	if err := md.Convert([]byte(source), &buf); err != nil {
		return "", fmt.Errorf("render markdown: %w", err)
	}

	rendered := buf.String()
	return template.HTML(rendered), nil //nolint:gosec // output is from goldmark with html.WithUnsafe(false) default
}
