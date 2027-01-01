package views

import (
	"cmp"
	"net/url"
	"slices"
	"strings"
	"time"

	"iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	spendviews "iamhero.dev/internal/spend/views"
)

// line is one session or hosted run as a row of the list.
type line struct {
	ID        string
	DetailURL string
	Open      bool // its details are asked for with the page
	Name      string
	Short     string
	FullID    string // shown as Short beside the name: of a hosted run, or of a session that shares its name
	State     lineState
	Task      string
	NoTab     string // the program that started it, when no tab shows it
	NoProject string // why no project is known
	Strip     model.ActivityStrip
	Used      string
	UsedTitle string
	Wall      time.Duration
	Last      time.Time
	Ago       string

	project, kind string
}

// lineState is the glyph of a line and what it stands for. Loud: the owner has
// to do something, so the line says it in words too. Said: so does this one, though
// there is nothing to do.
type lineState struct {
	Glyph, Class, Label, Title, Chip string
	Loud, Said                       bool
	Note                             bool // the title is shown beside the label where there is room
}

// Brief is the label on a line, where the name needs the room: its title and the
// text for a screen reader say that it is an estimate.
func (s lineState) Brief() string { return strings.TrimSuffix(s.Label, " (estimated)") }

// The kinds of work the lines are grouped by, in this order.
const (
	kindTasks   = "tasks"
	kindReviews = "reviews"
	kindOther   = "other sessions"
	kindHosted  = "hosted runs"
)

var kinds = []string{kindTasks, kindReviews, kindOther, kindHosted}

func stateOf(r *AllSessionRow) lineState {
	s := lineState{Glyph: "○", Class: quietLine, Label: r.Estimate.Label(), Title: estimateTitle(r), Chip: quietChip}
	switch r.Estimate {
	case model.EstimateStuck:
		s.Glyph, s.Class, s.Chip, s.Loud = "!", "t-sl-bad", "t-s-red", true
	case model.EstimateWaiting:
		s.Glyph, s.Class, s.Chip, s.Loud = "◐", "t-sl-wait", "t-s-amber", true
	case model.EstimateActive:
		s.Glyph, s.Class, s.Chip = "●", "t-sl-live", "t-s-green"
	}
	return s
}

func (v *AllSessionsView) sessionLine(r *AllSessionRow) line {
	l := line{
		ID: r.SessionID, DetailURL: detailURL(r.SessionID), Open: v.Open == r.SessionID,
		Name: r.DisplayName(), Short: shortSession(r.SessionID), State: stateOf(r), Task: r.TaskKey,
		Strip: r.Strip, Wall: r.LastEventAt.Sub(r.CreatedAt), Last: r.LastEventAt, Ago: ago(v.Now, r.LastEventAt),
		project: cmp.Or(v.Project, r.ProjectKey()), kind: kindOther,
	}
	if r.CreatedAt.IsZero() {
		l.Wall = 0
	}
	if !r.Closed {
		l.NoTab = r.Process.StartedBy()
	}
	if noProject(r) && l.project == "" {
		l.NoProject = noProjectTitle(r)
	}
	if v.nameIsShared(l.Name) {
		l.FullID = r.SessionID
	}
	if n := r.Tokens.Total(); n > 0 {
		l.Used, l.UsedTitle = spendviews.Tokens(n), usedText(r.Tokens)
	}
	switch role := r.RoleIn(l.project); {
	case role == model.RoleReviews:
		l.kind = kindReviews
	case role == model.RoleTasks || r.TaskKey != "":
		l.kind = kindTasks
	}
	return l
}

// nameIsShared: more sessions on the page have this name, so it does not say which
// one a line is.
func (v *AllSessionsView) nameIsShared(name string) bool {
	n := 0
	for i := range v.Rows {
		if name != "" && v.Rows[i].DisplayName() == name {
			n++
		}
	}
	return n > 1
}

// group is the lines of one project that do one kind of work.
type group struct {
	ID, Project, Kind string
	Lines             []line
	Open              bool
}

func (g group) wall() time.Duration {
	var sum time.Duration
	for i := range g.Lines {
		sum += g.Lines[i].Wall
	}
	return sum
}

// groups are the live lines: a project comes where its first line does (the
// ones that need the owner are first), and its kinds stand together.
func (v *AllSessionsView) groups() []group {
	var lines []line
	live := v.Live()
	for i := range live {
		lines = append(lines, v.sessionLine(&live[i]))
	}
	for _, r := range v.Runs {
		if v.runIsLive(r) {
			lines = append(lines, v.hostedLine(r))
		}
	}
	var projects []string
	for i := range lines {
		if !slices.Contains(projects, lines[i].project) {
			projects = append(projects, lines[i].project)
		}
	}
	var out []group
	for _, p := range projects {
		for _, k := range kinds {
			g := group{ID: "sgrp-" + url.PathEscape(p+"-"+k), Project: p, Kind: k}
			for i := range lines {
				if lines[i].project == p && lines[i].kind == k {
					lines[i].NoProject = "" // the group says it
					g.Lines = append(g.Lines, lines[i])
				}
			}
			if len(g.Lines) > 0 {
				out = append(out, g)
			}
		}
	}
	return out
}

// idleGroup is every line that nobody works in, the newest first.
func (v *AllSessionsView) idleGroup() group {
	var g group
	idle := v.Idle()
	for i := range idle {
		g.Lines = append(g.Lines, v.sessionLine(&idle[i]))
	}
	for _, r := range v.Runs {
		if !v.runIsLive(r) {
			g.Lines = append(g.Lines, v.hostedLine(r))
		}
	}
	slices.SortStableFunc(g.Lines, func(a, b line) int { return b.Last.Compare(a.Last) })
	for i := range g.Lines {
		if g.Lines[i].Task == "" { // the groups say it, here the line has to
			g.Lines[i].Task = g.Lines[i].project
		}
		g.Open = g.Open || g.Lines[i].Open
	}
	return g
}

func (v *AllSessionsView) empty() bool { return len(v.Rows)+len(v.Runs) == 0 }

func (v *AllSessionsView) liveCount() int {
	n := len(v.Live())
	for _, r := range v.Runs {
		if v.runIsLive(r) {
			n++
		}
	}
	return n
}

// linkIsDead: the address names a session that the page does not list.
func (v *AllSessionsView) linkIsDead() bool {
	return v.Open != "" &&
		!slices.ContainsFunc(v.Rows, func(r AllSessionRow) bool { return r.SessionID == v.Open }) &&
		!slices.ContainsFunc(v.Runs, func(r *runnermodel.Run) bool { return hostedID(r) == v.Open })
}

// url is the address of the list, for its refresh. What is open stays open by
// itself, so it is not named.
func (v *AllSessionsView) url() string {
	if v.Project == "" {
		return "/sessions"
	}
	return "/sessions?project=" + url.QueryEscape(v.Project)
}

func detailURL(sessionID string) string { return "/sessions/" + url.PathEscape(sessionID) + "/detail" }
