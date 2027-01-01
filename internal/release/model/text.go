package model

import (
	"path"
	"slices"
	"strings"
)

// docNames are Markdown files that are documentation in whatever folder they lie.
var docNames = []string{
	"agents.md", "claude.md", "readme.md", "changelog.md", "contributing.md",
	"code_of_conduct.md", "security.md", "support.md", "license.md",
}

// TextOnly reports whether files, both names of a rename among them, are only
// texts for people and agents, which no program is built from: all under docs/
// and .claude/; Markdown of the top folder, under oss/ (release notes and the
// files of the public repository) and .github/; and docNames anywhere. Another
// Markdown file may be part of a program, as a page or a prompt, so it counts as
// code. No file at all is not a text either.
func TextOnly(files []string) bool {
	return len(files) > 0 && !HasCode(files)
}

// HasCode reports whether one of files is not a text; true also proves it for a
// list that was cut.
func HasCode(files []string) bool {
	return slices.ContainsFunc(files, func(f string) bool { return !isText(f) })
}

func isText(file string) bool {
	top, _, nested := strings.Cut(file, "/")
	if nested && (top == "docs" || top == ".claude") {
		return true
	}
	name := strings.ToLower(path.Base(file))
	if !strings.HasSuffix(name, ".md") {
		return false
	}
	return !nested || top == "oss" || top == ".github" || slices.Contains(docNames, name)
}
