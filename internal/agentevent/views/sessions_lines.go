package views

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	runnermodel "iamhero.dev/internal/runner/model"
	"iamhero.dev/pkg/utc"
)

// RecentLine is one session or hosted run of the last hour in the project's panel.
type RecentLine struct {
	line
	Role, Where string
	Started     time.Time
	// Ended: a session that is over, or whose machine looks gone.
	Ended bool
	// Orchestrator, USD and CostGap are of a hosted run; CostGap: a part of its
	// price is not known.
	Orchestrator bool
	USD          float64
	CostGap      bool
}

// LastHour are the sessions and hosted runs heard of in the last hour: those that
// need the owner first, then the newest. The order is by their start, so that it
// stays while they work.
func (v *AllSessionsView) LastHour() []RecentLine {
	var out []RecentLine
	recent := func(at time.Time) bool { return v.Now.Sub(at) < model.PausedWindow }
	for i := range v.Rows {
		if r := &v.Rows[i]; recent(r.LastEventAt) {
			out = append(out, RecentLine{line: v.sessionLine(r), Role: "orchestrator " + roleText(r.RoleIn(v.Project)), Where: whereText(r), Started: r.CreatedAt,
				Ended: r.Estimate == model.EstimateOffline})
		}
	}
	for _, r := range v.Runs {
		if recent(hostedLast(r)) {
			out = append(out, RecentLine{line: v.hostedLine(r), Role: hostedKind(r), Where: hostedWhere(r), Started: r.CreatedAt,
				Orchestrator: r.Orchestrator != nil, USD: r.Hosted.CostUSD, CostGap: priceHasGap(r)})
		}
	}
	slices.SortStableFunc(out, func(a, b RecentLine) int {
		if a.State.Loud != b.State.Loud {
			if a.State.Loud {
				return -1
			}
			return 1
		}
		return cmp.Or(b.Started.Compare(a.Started), cmp.Compare(a.ID, b.ID))
	})
	return out
}

func priceHasGap(r *runnermodel.Run) bool { return r.Cost().Unknown > 0 }

// panelRow is a line of the panel. Title is what the line has no room for.
type panelRow struct {
	ID, Href, Name, Title string
	Short, FullID         string
	State                 lineState
	NoTab, Task, Ago      string
	Last                  time.Time
}

// panel is the content of the project's panel.
type panel struct {
	Open, Runs, Earlier []panelRow
	// RunCount counts the runs behind Runs, where all of the orchestrator are one line.
	RunCount int
	Spent    string
}

func (p panel) total() int { return len(p.Open) + p.RunCount }

// lastHour sorts the lines into the parts of the panel. A run that needs the owner
// stands with the open sessions: folded away it would be missed.
func (v SessionsView) lastHour() panel {
	var p panel
	var usd float64
	var gap bool
	var orchestrator []RecentLine
	for i := range v.Recent {
		l := &v.Recent[i]
		switch {
		case l.Ended:
			p.Earlier = append(p.Earlier, v.endedRow(l))
		case l.kind != kindHosted || l.State.Loud:
			p.Open = append(p.Open, v.recentRow(l))
		default:
			p.RunCount++
			usd, gap = usd+l.USD, gap || l.CostGap
			if l.Orchestrator {
				orchestrator = append(orchestrator, *l)
			} else {
				p.Runs = append(p.Runs, v.recentRow(l))
			}
		}
	}
	if len(orchestrator) > 0 {
		p.Runs = append([]panelRow{v.orchestratorRow(orchestrator)}, p.Runs...)
	}
	if p.RunCount > 0 {
		if p.Spent = todayText(usd, gap); p.Spent == notKnown {
			p.Spent = "price " + notKnown
		}
	}
	for i := range v.Sessions {
		s := &v.Sessions[i]
		if !slices.ContainsFunc(v.Recent, func(l RecentLine) bool { return l.ID == s.SessionID }) {
			p.Earlier = append(p.Earlier, v.earlierRow(s))
		}
	}
	return p
}

func (v SessionsView) recentRow(l *RecentLine) panelRow {
	started := ""
	if !l.Started.IsZero() {
		started = " · started " + l.Started.UTC().Format("01-02 15:04 UTC")
	}
	r := panelRow{ID: l.ID, Href: v.openURL(l.ID), Name: cmp.Or(l.Name, l.Short), State: l.State, NoTab: l.NoTab, Task: l.Task, Ago: l.Ago, Last: l.Last}
	r.Title = r.Name + " · " + l.Role + " · " + l.Where + started
	if l.Name != "" && l.FullID != "" {
		r.Short, r.FullID = l.Short, l.FullID
	}
	return r
}

// endedRow is a session of the last hour that is over. What the project knows of it
// is said here too: it has no second line.
func (v SessionsView) endedRow(l *RecentLine) panelRow {
	r := v.recentRow(l)
	r.nameWithID(l.ID)
	if i := slices.IndexFunc(v.Sessions, func(s model.ProjectSession) bool { return s.SessionID == l.ID }); i >= 0 {
		s := &v.Sessions[i]
		r.Task = cmp.Or(r.Task, s.TaskKey)
		r.addTitle(l.ID, s.Branch, span(s.First, s.Last), strconv.Itoa(s.Events)+" events")
	} else {
		r.addTitle(l.ID)
	}
	return r
}

// nameWithID puts the short id beside the name; a session without a name is
// called by it already.
func (r *panelRow) nameWithID(id string) {
	if short := shortSession(id); r.Name != short {
		r.Short, r.FullID = short, id
	}
}

func (r *panelRow) addTitle(parts ...string) {
	for _, more := range parts {
		if more != "" {
			r.Title += " · " + more
		}
	}
}

// orchestratorRow is all runs of the orchestrator on one line: one starts every few
// minutes, and what each did is on the orchestrator card.
func (v SessionsView) orchestratorRow(all []RecentLine) panelRow {
	r := v.recentRow(&all[0]) // the newest
	r.ID, r.Href, r.Short, r.FullID = "orchestrator", v.allURL(), "", ""
	r.Name = "Orchestrator · " + strconv.Itoa(len(all)) + " runs"
	if len(all) == 1 {
		r.Name = "Orchestrator · 1 run"
	}
	r.Title = r.Name + " in the last hour"
	for i := range all {
		if all[i].Last.After(r.Last) {
			r.Last, r.Ago = all[i].Last, all[i].Ago
		}
	}
	return r
}

// earlierRow is a session of the last 30 days that was not heard of in the last hour.
func (v SessionsView) earlierRow(s *model.ProjectSession) panelRow {
	known, ok := v.Known[s.SessionID]
	r := panelRow{ID: s.SessionID, Name: known.DisplayName(), State: lineState{Glyph: "○", Class: quietLine, Title: "nobody works in it"}, Task: s.TaskKey, Ago: ago(v.now(), s.Last), Last: s.Last}
	if ok && isLive(&known) && known.Estimate != model.EstimateIdle {
		r.State = stateOf(&known)
	}
	if ok && v.now().Sub(s.Last) < agentevent.RecentSessionsWindow {
		r.Href = v.openURL(s.SessionID)
	}
	if r.Name == "" {
		r.Name = shortSession(s.SessionID)
	}
	r.nameWithID(s.SessionID)
	r.Title = r.Name
	r.addTitle(s.SessionID, s.Machine, s.Branch, span(s.First, s.Last), strconv.Itoa(s.Events)+" events")
	return r
}

// now is the time of the read; a hub without a board does not say it.
func (v SessionsView) now() time.Time {
	if v.Now.IsZero() {
		return utc.Now()
	}
	return v.Now
}

// span renders first → last in UTC, the date only once when both are on
// the same day ("2026-11-26 11:33 → 19:24"), so a phone row stays short.
func span(first, last time.Time) string {
	f, l := first.UTC(), last.UTC()
	if f.Format("2006-01-02") == l.Format("2006-01-02") {
		return f.Format("2006-01-02 15:04") + " → " + l.Format("15:04")
	}
	return f.Format("2006-01-02 15:04") + " → " + l.Format("2006-01-02 15:04")
}
