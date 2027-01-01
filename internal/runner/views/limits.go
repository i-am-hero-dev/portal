package views

import (
	"fmt"
	"math"
	"time"

	"github.com/a-h/templ"

	"iamhero.dev/internal/claudelimits"
	"iamhero.dev/internal/runner/model"
)

// limitBar is one row of a profile's usage: a window's name, its bar and the
// words next to it. Everything in it is computed here from numbers the hub
// cleaned, never copied from the machine as text.
type limitBar struct {
	Label   string // "weekly" or "5-hour"
	Known   bool
	Percent int    // 0..100, rounded; only when Known
	Width   string // CSS width of the fill, from Percent
	Resets  string // "resets Sat 09:00 UTC", "" when the reset time is not known
	Stale   bool   // the number is older than an hour
	Age     string // "3h ago", for the stale mark
	Unknown string // why there is no number: "not signed in", "not reported"…
	Alert   string // the fill colour class: ok / warn / high
}

// reasonWords are the words for the reasons a runner can give (the hub keeps
// only these, see claudelimits.Limits.Clean).
var reasonWords = map[string]string{
	claudelimits.ReasonNoFolder:    "folder gone",
	claudelimits.ReasonNotSignedIn: "not signed in",
	claudelimits.ReasonNotMeasured: "not measured yet",
	claudelimits.ReasonUnavailable: "source unavailable",
}

// profileBars is the rows to show under a profile, or nil when the runner
// reported nothing about its limits at all (an older runner): then the page
// shows no limits line rather than a made-up one.
func profileBars(p model.Profile, now time.Time) []limitBar {
	l := p.Limits
	if l == nil {
		return nil
	}
	return []limitBar{windowBar("weekly", l.Weekly, l, now), windowBar("5-hour", l.FiveHour, l, now)}
}

func windowBar(label string, w claudelimits.Window, l *claudelimits.Limits, now time.Time) limitBar {
	b := limitBar{Label: label}
	if !w.Known() {
		b.Unknown = unknownWords(l)
		return b
	}
	pct := int(math.Round(math.Min(100, math.Max(0, *w.Used))))
	b.Known, b.Percent, b.Width = true, pct, fmt.Sprintf("%d%%", pct)
	switch {
	case pct >= 90:
		b.Alert = "high"
	case pct >= 70:
		b.Alert = "warn"
	default:
		b.Alert = "ok"
	}
	if w.ResetsAt != nil {
		b.Resets = "resets " + resetWords(*w.ResetsAt, now)
	}
	if claudelimits.StaleAt(w.At, now) {
		b.Stale, b.Age = true, ageWords(now.Sub(w.At))
	}
	return b
}

// unknownWords says why a window has no number: the reason when the whole read
// failed, else that this window was not reported (an account without a 5-hour
// limit shows none).
func unknownWords(l *claudelimits.Limits) string {
	if w, ok := reasonWords[l.Reason]; ok {
		return w
	}
	return "not reported"
}

// resetWords is "Sat 09:00 UTC" for a reset within the next week, with the
// date when it is further off or already past. UTC, because the hub does not
// know the viewer's zone and a time without a zone would be a guess.
func resetWords(t, now time.Time) string {
	t = t.UTC()
	if t.Before(now) {
		return t.Format("2006-01-02 15:04") + " UTC"
	}
	if t.Sub(now) < 6*24*time.Hour {
		return t.Format("Mon 15:04") + " UTC"
	}
	return t.Format("Mon 2006-01-02 15:04") + " UTC"
}

// ageWords is a short age: "5m", "3h", "2d".
func ageWords(d time.Duration) string {
	switch {
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	}
	return fmt.Sprintf("%dd ago", int(d.Hours()/24))
}

// fillStyle is the fill's inline style. The width is built from an integer
// 0..100 and the colour from a fixed list, so nothing from the machine
// reaches the style.
func fillStyle(b limitBar) templ.SafeCSS {
	return templ.SafeCSS("display:block;height:100%;width:" + b.Width + ";background:" + fillColour(b))
}

// fillColour: the accent for a normal reading, amber and red as the limit
// gets close (docs/design-language.md colour channels).
func fillColour(b limitBar) string {
	if b.Stale {
		return "var(--t-dim)" // grey, not a dimmed alert colour: not current, so no alarm
	}
	switch b.Alert {
	case "high":
		return "var(--t-red)"
	case "warn":
		return "var(--t-amber)"
	}
	return "var(--t-orange)"
}

// meterText is the screen-reader text of a bar: the percent with its
// freshness and reset, so a stale reading does not sound current.
func meterText(b limitBar) string {
	s := fmt.Sprintf("%d%% used", b.Percent)
	if b.Stale {
		s += ", reading " + b.Age
	}
	if b.Resets != "" {
		s += ", " + b.Resets
	}
	return s
}

// itoa keeps the templates free of strconv imports.
func itoa(n int) string { return fmt.Sprint(n) }

// trackStyle is the bar's track.
func trackStyle() templ.SafeCSS {
	// A visible edge keeps the track readable on both themes (non-text contrast).
	return templ.SafeCSS("display:inline-block;width:6rem;height:8px;background:var(--t-grid);border:1px solid var(--t-dim);vertical-align:middle;")
}

// WarningKey is the key of a profile's warning in PageData.LimitWarnings.
func WarningKey(runnerID, profile string) string { return runnerID + "\x00" + profile }
