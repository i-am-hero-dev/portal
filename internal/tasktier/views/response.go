// Package views renders the task tier screens: the block on the project page
// and the editors for the user's and a project's set.
package views

import (
	"regexp"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/reponame"
)

// BlockView is what the project page block shows.
type BlockView struct {
	ProjectID string
	Active    *tasktier.Active
	// Err is set when the sets could not be resolved at all (a database
	// failure): the block then says so instead of failing the whole page.
	Err string
}

// EditorView is one editor page: the user's set or a project's.
type EditorView struct {
	// Project is "" for the user's own set.
	ProjectID, ProjectKey, ProjectName string
	// Text is the tier.yaml text in the textarea (what was typed, or the stored set).
	Text string
	// Issues are what is wrong with Text; Notice is the one-line result of an action.
	Issues []tasktier.Issue
	Notice string
	// HasProjectSet: the project has its own set (offers "remove").
	HasProjectSet bool
	// Active is what is in force for the project, to show when it is not this set.
	Active *tasktier.Active
	// Check is the live check of Text shown under the editor (see CheckView).
	Check CheckView
}

// CheckView is the result of checking the editor's text without saving it:
// the issues, or what the set has when there are none.
type CheckView struct {
	Issues []tasktier.Issue
	// Tiers and Reviews are how many the set has; Version is its hash.
	Tiers, Reviews int
	Version        string
}

// BadLines lists the lines that have an issue, "3,7", for the highlighter
// in static/js/yaml-editor.js to mark. Issues without a line are left out.
func (v CheckView) BadLines() string {
	var out []string
	seen := map[int]bool{}
	for _, is := range v.Issues {
		if is.Line > 0 && !seen[is.Line] {
			seen[is.Line] = true
			out = append(out, strconv.Itoa(is.Line))
		}
	}
	return strings.Join(out, ",")
}

// IsProject reports whether the editor is for a project's set.
func (v *EditorView) IsProject() bool { return v.ProjectID != "" }

// CheckURL is where the textarea posts its text to be checked, not saved.
func (v *EditorView) CheckURL() string { return v.ActionURL() + "/check" }

// ActionURL is the form's save URL.
func (v *EditorView) ActionURL() string {
	if v.IsProject() {
		return "/projects/" + v.ProjectID + "/tiers"
	}
	return "/settings/tiers"
}

// shaRe and the repo name check gate the GitHub link: only a plain owner/name and a hex sha
// make it into a URL.
var (
	shaRe = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
)

// fileURL is the link to the tier.yaml that was read, "" when the repo or sha
// is not a plain name (the link is then simply not shown).
func fileURL(a *tasktier.Active) string {
	if a.Source != tasktier.SourceRepo || !reponame.Valid(a.Repo) || !shaRe.MatchString(a.SHA) {
		return ""
	}
	return "https://github.com/" + a.Repo + "/blob/" + a.SHA + "/.iamhero/tier.yaml"
}

// shortSHA is the first seven characters.
func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

// clock formats a read time for the page.
func clock(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

// joinPaths lists a tier's globs on one line.
func joinPaths(p []string) string { return strings.Join(p, "  ") }
