package codelimits

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"unicode/utf8"
)

const (
	commentLinesMax = 3
	commentWidthMax = 100
)

type oversized struct {
	text                string
	start, lines, width int
}

// Match whole groups so joining two short comments by removing a blank line counts too.
func commentSizeChanges(file, old string, raw []byte) []string {
	if !handWritten(file) {
		return nil
	}
	parts := strings.Split(file, "/")
	for _, dir := range parts[:len(parts)-1] {
		if skipDir(dir) {
			return nil
		}
	}
	now := oversizedComments(file, raw)
	if len(now) == 0 {
		return nil
	}
	had := make(map[string]int)
	for _, c := range oversizedComments(file, []byte(old)) {
		had[c.text]++
	}
	var out []string
	for _, c := range now {
		if had[c.text]--; had[c.text] < 0 {
			out = append(out, fmt.Sprintf("%s:%d: comment has %d lines, longest %d characters; limit %d lines of %d characters", file, c.start, c.lines, c.width, commentLinesMax, commentWidthMax))
		}
	}
	return out
}

func oversizedComments(file string, raw []byte) []oversized {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, file, raw, parser.ParseComments|parser.SkipObjectResolution)
	if err != nil || ast.IsGenerated(f) {
		return nil
	}
	docs := publicDocs(f)
	var out []oversized
	for _, group := range f.Comments {
		if docs[group] || (group.End() < f.Package && licenseHeader(group)) {
			continue
		}
		var c oversized
		var lines []string
		for _, item := range group.List {
			if directive(item.Text) {
				continue
			}
			if c.start == 0 {
				c.start = fs.PositionFor(item.Pos(), false).Line
			}
			body, block := strings.CutPrefix(item.Text, "/*")
			if block {
				body = strings.TrimSuffix(body, "*/")
			} else {
				body = strings.TrimPrefix(body, "//")
			}
			for _, line := range strings.Split(body, "\n") {
				line = strings.TrimSpace(line)
				lines = append(lines, line)
				c.width = max(c.width, utf8.RuneCountInString(line))
			}
		}
		if len(lines) > commentLinesMax || c.width > commentWidthMax {
			c.lines, c.text = len(lines), strings.Join(lines, "\n")
			out = append(out, c)
		}
	}
	return out
}

func licenseHeader(g *ast.CommentGroup) bool {
	s := strings.ToLower(g.Text())
	return strings.HasPrefix(s, "copyright") || strings.HasPrefix(s, "spdx-license-identifier:") || strings.HasPrefix(s, "licensed under")
}

func directive(s string) bool {
	for _, prefix := range []string{"//go:", "// +build ", "//line ", "/*line ", "//nolint:", "//nolint ", "//lint:", "// #cgo "} {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return s == "//nolint"
}

func publicDocs(f *ast.File) map[*ast.CommentGroup]bool {
	docs := map[*ast.CommentGroup]bool{f.Doc: true}
	// Keep only exported declarations in this private syntax tree.
	ast.FileExports(f)
	ast.Inspect(f, func(n ast.Node) bool {
		switch x := n.(type) {
		case *ast.FuncDecl:
			docs[x.Doc] = true
			return false
		case *ast.GenDecl:
			docs[x.Doc] = true
		case *ast.TypeSpec:
			docs[x.Doc] = true
		case *ast.ValueSpec:
			docs[x.Doc] = true
		case *ast.Field:
			docs[x.Doc] = true
		}
		return true
	})
	return docs
}
