// Package views — goals_view.go holds the data the Goals page (project PRD)
// renders: versions with their diff against the version before.
package views

import (
	"encoding/json"
	"fmt"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/linediff"
)

// PRDTemplate is the starting text of an empty PRD: headings only, so an
// untouched template cannot pass for content (the service refuses a PRD that
// is only headings). The owner keeps, renames or drops the sections.
const PRDTemplate = `## Why it exists

## Users

## What they get

## How it earns

## Goals

## Non-goals

## Current focus
`

// diffContext is how many unchanged lines are kept around a change; longer
// unchanged runs fold into one "… N unchanged lines" row.
const diffContext = 2

// DiffRow is one row of a version diff as the page shows it.
type DiffRow struct {
	// Mark is "+", "−", " " or "…" for a folded run.
	Mark string
	Text string
	Op   linediff.Op
}

// VersionView is one saved PRD version with its diff to the previous one.
type VersionView struct {
	When   string
	Author string
	Reason string
	// Added and Removed count changed lines, for the row summary.
	Added, Removed int
	Rows           []DiffRow
}

// DraftView is a proposed PRD waiting for the owner, with its diff against
// the PRD in force.
type DraftView struct {
	When string
	// Author proposed it; drafts only come through tokens (MCP propose_prd),
	// so the page always marks them as proposals (cyan ◆).
	Author string
	Note   string
	// Vals is the hx-vals JSON of the accept/reject buttons: the token of
	// this draft, so a draft replaced after the page loaded is not accepted.
	Vals string
	// Added and Removed count changed lines against the current PRD.
	Added, Removed int
	Rows           []DiffRow
}

// GoalsData is everything the Goals page needs.
type GoalsData struct {
	Project  *model.Project
	Versions []VersionView
	// Draft is nil when nobody proposed a PRD.
	Draft *DraftView
	// Editing shows the editor instead of the rendered PRD.
	Editing bool
	// EditText is the editor's starting text (the PRD, or the template).
	EditText string
	// Chat shows the goals chat (the PRD interview) under the PRD.
	Chat bool
}

// NewGoalsData builds the page data; versions come newest first.
func NewGoalsData(p *model.Project, versions []*model.PRDVersion, editing bool) GoalsData {
	d := GoalsData{Project: p, Editing: editing, EditText: p.PRD}
	if d.EditText == "" {
		d.EditText = PRDTemplate
	}
	if dr := p.PRDDraft; dr != nil {
		author := dr.AuthorName
		if author == "" {
			author = dr.AuthorType
		}
		vals, _ := json.Marshal(map[string]string{"token": dr.Token()}) //nolint:errcheck // a string map always marshals
		d.Draft = &DraftView{When: dr.ProposedAt.UTC().Format("2006-01-02 15:04"), Author: author, Note: dr.Note, Vals: string(vals)}
		d.Draft.Added, d.Draft.Removed, d.Draft.Rows = diffRows(p.PRD, dr.Text)
	}
	// The service reads one version more than is shown: it is only the base
	// of the oldest shown diff.
	for i, v := range versions {
		if i == model.PRDVersionsShown {
			break
		}
		prev := ""
		if i+1 < len(versions) {
			prev = versions[i+1].Text
		}
		d.Versions = append(d.Versions, versionView(v, prev))
	}
	return d
}

func versionView(v *model.PRDVersion, prev string) VersionView {
	author := v.AuthorName
	if author == "" {
		author = v.AuthorType
	}
	vv := VersionView{When: v.ChangedAt.UTC().Format("2006-01-02 15:04"), Author: author, Reason: v.Reason}
	vv.Added, vv.Removed, vv.Rows = diffRows(prev, v.Text)
	return vv
}

// diffRows diffs two texts and returns the changed-line counts and the
// folded rows the page shows.
func diffRows(from, to string) (added, removed int, rows []DiffRow) {
	lines := linediff.Lines(from, to)
	for _, l := range lines {
		switch l.Op {
		case linediff.Added:
			added++
		case linediff.Removed:
			removed++
		}
	}
	return added, removed, foldRows(lines)
}

// foldRows keeps changed lines with diffContext unchanged lines around them.
func foldRows(lines []linediff.Line) []DiffRow {
	keep := make([]bool, len(lines))
	for i, l := range lines {
		if l.Op == linediff.Same {
			continue
		}
		for j := max(0, i-diffContext); j <= min(len(lines)-1, i+diffContext); j++ {
			keep[j] = true
		}
	}
	var rows []DiffRow
	folded := 0
	flush := func() {
		if folded > 0 {
			rows = append(rows, DiffRow{Mark: "…", Text: fmt.Sprintf("%d unchanged lines", folded)})
			folded = 0
		}
	}
	for i, l := range lines {
		if !keep[i] {
			folded++
			continue
		}
		flush()
		rows = append(rows, DiffRow{Mark: mark(l.Op), Text: l.Text, Op: l.Op})
	}
	flush()
	return rows
}

func mark(op linediff.Op) string {
	switch op {
	case linediff.Added:
		return "+"
	case linediff.Removed:
		return "−"
	default:
		return " "
	}
}

// goalsURL is the Goals page path; the id is a hex ObjectID, so it is safe
// in a path without escaping.
func goalsURL(d GoalsData) string {
	return "/projects/" + d.Project.ID.Hex() + "/goals"
}

// prdUpdated is the "updated …" note next to the PRD heading.
func prdUpdated(p *model.Project) string {
	if p.PRDUpdatedAt == nil {
		return ""
	}
	return "updated " + p.PRDUpdatedAt.UTC().Format("2006-01-02")
}

// diffClass picks the row style; the +/− mark carries the meaning too, so
// the diff still reads without colour.
func diffClass(op linediff.Op, mark string) string {
	switch {
	case op == linediff.Added:
		return "t-prd-add"
	case op == linediff.Removed:
		return "t-prd-del"
	case mark == "…":
		return "t-prd-fold"
	default:
		return "t-prd-same"
	}
}
