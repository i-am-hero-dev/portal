// Package views renders the orchestrator card and settings page of a project.
package views

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/internal/sessionrelay"
)

// CardView is the card of the project page.
type CardView struct {
	ProjectID, ProjectKey string
	// Said is what a change did, for a screen reader; "" when nothing changed.
	Said string
	*orchestrator.State
	// Work are the tasks handed out, claimed or under review, in the order of
	// the list.
	Work []Held
	// Log is a page of the orchestrator's own runs, Before the cursor it
	// comes after (zero: the newest page), Older: there are more after it.
	Log    []orchestrator.LoggedRun
	Before orchestrator.RunCursor
	Older  bool
}

func (v *CardView) url() string { return "/projects/" + v.ProjectID + "/orchestrator" }

func (v *CardView) settingsURL() string {
	return "/projects/" + v.ProjectID + "/settings/orchestrator"
}

// reviewsURL opens the run defaults of this project, where its hand-overs get
// their automatic review.
func (v *CardView) reviewsURL() string {
	return "/settings/runners?project=" + url.QueryEscape(v.ProjectKey) + "#run-defaults"
}

func (v *CardView) triggers() string {
	s := ""
	if v.Session != nil && !v.Session.TaskID.IsZero() {
		s = ", run-changed-" + v.Session.TaskID.Hex() + " from:body delay:1s, run-changed from:body delay:1s"
	}
	return "fresh-refresh, orchestrator-changed-" + v.ProjectID + " from:body, orchestrator-changed from:body, poll-5m from:body, spend-changed-" + v.ProjectID + " from:body delay:2s, gtd-changed from:body delay:2s" + s
}

func (v *CardView) chip() string {
	switch v.status() {
	case orchestrator.StatusRunning:
		return "t-s-green"
	case orchestrator.StatusPaused:
		return "t-s-amber"
	case orchestrator.StatusLimit:
		return "t-s-red"
	}
	return "t-s-out"
}

// blocked: the reason is of the last try, so it says nothing while it runs, is
// paused or has spent the money of the day.
func (v *CardView) blocked() bool {
	return v.Settings.NotStarted != "" && v.Status == orchestrator.StatusWaiting
}

func short(id string) string { return id[:min(8, len(id))] }

func clock(t time.Time) string { return t.UTC().Format("2006-01-02 15:04 UTC") }

// What a session is for, as the form sends it before the session id.
const (
	UseTasks   = model.UseTasks
	UseReviews = model.UseReviews
)

// choice is a session in the form. Use is "" for one that is not used.
type choice struct {
	orchestrator.Session
	Use   string
	Ended bool
	Since string // when a gone session was last seen, "" while it lives
}

func (c *choice) label() string {
	name := c.Name
	if name == "" {
		name = "session " + short(c.ID)
	}
	return name
}

// keyName says why a session can be given nothing.
func (c *choice) keyName() string {
	if c.KeyRole == "" {
		return "its key allows no work"
	}
	return strings.ToLower(c.KeyRole)
}

// agent names the program of the session: a reviewer is chosen by it.
func (c *choice) agent() string {
	switch {
	case strings.HasPrefix(c.ID, sessionrelay.CodexPrefix):
		return "Codex"
	case strings.HasPrefix(c.ID, sessionrelay.PiPrefix):
		return "Pi"
	}
	return "Claude"
}

// SettingsView is the settings form.
type SettingsView struct {
	ProjectID, ProjectName, ProjectKey string
	Kept                               []string // choices of the sessions that are not shown
	On, Paused, Saved                  bool
	Goal, Executors, Daily, Heartbeat  string
	HandOut                            string // model.HandOutAll, HandOutGoal or HandOutOff
	ReviewsDaily                       string // "" without a limit of their own
	Spent, SpentReviews                string // today; Spent is what counts against the daily limit
	Shared                             bool   // the reviews have no limit of their own
	Sessions                           []choice
	Version                            int64 // of the settings the form shows
}

// goneAt is the time of day, with the day when that is not today.
func goneAt(gone, now time.Time) string {
	switch {
	case gone.IsZero():
		return ""
	case gone.UTC().Format(time.DateOnly) == now.UTC().Format(time.DateOnly):
		return gone.UTC().Format("15:04") + " UTC"
	}
	return gone.UTC().Format("2 Jan 15:04") + " UTC"
}

// NewSettingsView shows the stored settings. A stored session that is not open
// any more stays in the list, so that the owner sees it and can drop it.
func NewSettingsView(p *projectmodel.Project, st *orchestrator.State, open []orchestrator.Session) *SettingsView {
	s := st.Settings
	v := &SettingsView{
		ProjectID: p.ID.Hex(), ProjectName: p.Name, ProjectKey: p.Key, On: s.On, Paused: s.Paused, Goal: s.Goal, HandOut: s.HandOut,
		Executors: strconv.Itoa(s.Executors), Heartbeat: strconv.Itoa(s.Heartbeat), Version: s.Version,
		Spent: spentUSD(&st.Daily().Spent), SpentReviews: spentUSD(&st.Reviews), Shared: s.ReviewUSD == nil,
	}
	if s.ReviewUSD != nil {
		v.ReviewsDaily = strconv.FormatFloat(*s.ReviewUSD, 'f', -1, 64)
	}
	if s.DailyUSD > 0 {
		v.Daily = strconv.FormatFloat(s.DailyUSD, 'f', -1, 64)
	}
	for _, o := range open {
		use := s.Use(o.ID)
		if o.Refuses(use) {
			use = ""
		}
		switch {
		case !o.Expired(st.At):
			v.Sessions = append(v.Sessions, choice{Session: o, Use: use, Ended: o.Ended, Since: goneAt(o.GoneSince, st.At)})
		case use != "": // not shown, but Save must not forget what was chosen
			v.Kept = append(v.Kept, use+":"+o.ID)
		}
	}
	for _, id := range slices.Concat(s.Sessions, s.Reviewers) {
		if !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id }) {
			v.Sessions = append(v.Sessions, choice{Session: orchestrator.Session{ID: id}, Use: s.Use(id), Ended: true})
		}
	}
	return v
}

func (v *SettingsView) url() string { return "/projects/" + v.ProjectID + "/settings/orchestrator" }
