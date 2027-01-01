// Package views draws the security scan card of the project page and its settings page.
package views

import (
	"fmt"
	"net/url"
	"strconv"
	"time"

	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/internal/secscan/modelread"
	"iamhero.dev/internal/secscan/rules"
)

// CardView is what the card shows.
type CardView struct {
	ProjectID string
	Scan      *model.Scan
	Findings  []model.Finding
	Total     int
	// Ready is false when this iamhero has no GitHub App, so nothing is read.
	Ready bool
	// CanAsk is false when it has no key for a model.
	CanAsk bool
	Said   string
}

func (v *CardView) url() string { return "/projects/" + v.ProjectID + "/security-scan" }

func (v *CardView) triggers() string {
	return "fresh-refresh, scan-changed-" + v.ProjectID + " from:body, scan-changed from:body, poll-offline-5m from:body"
}

// chip is the state in a word or two, and its colour.
func (v *CardView) chip() (text, class string) {
	switch last := v.Scan.Last; {
	case !v.Scan.On():
		return "OFF", "t-s-out"
	case !v.Ready:
		return "NO GITHUB", "t-s-amber"
	case last == nil:
		return "WAITING", "t-s-out"
	case len(last.Problems) > 0 || v.read() != nil && len(v.read().Problems) > 0:
		return "NOT COMPLETE", "t-s-amber"
	case v.Scan.ReadsOn() && !v.CanAsk:
		return "NO MODEL KEY", "t-s-amber"
	default:
		return "COMPLETE", "t-s-green"
	}
}

// read is how the last reading by a model ended, nil when that is off or was not yet.
func (v *CardView) read() *model.ReadResult {
	if v.Scan.Last == nil || !v.Scan.ReadsOn() {
		return nil
	}
	return v.Scan.Last.Read
}

func (v *CardView) modelLine() string {
	switch r := v.read(); {
	case !v.Scan.ReadsOn():
		return "off"
	case !v.CanAsk:
		return "this iamhero has no Anthropic key, so it cannot ask a model"
	case r == nil:
		return "the next scan only notes where each repo stands; a model reads from the one after it"
	default:
		cost := fmt.Sprintf("$%.2f", r.USD)
		if r.Unpriced {
			cost = "more than " + cost
		}
		return fmt.Sprintf("last scan: %s read · %s · %s", count(r.Commits, "commit"), count(r.Found, "finding"), cost)
	}
}

// passLabel tells the two buttons of a repo apart.
func passLabel(repo string, byModel bool) string {
	if byModel {
		return "I looked, go on: " + repo + ", model"
	}
	return "I looked, go on: " + repo + ", rules"
}

// says is a finding in words.
func says(f *model.Finding) string {
	if kind := modelread.Says(f.Rule); kind != "" {
		return kind
	}
	return rules.Says(f.Rule)
}

func stamp(t time.Time) string { return t.UTC().Format("2006-01-02 15:04") + " UTC" }

func (v *CardView) lastLine() string {
	l := v.Scan.Last
	if l == nil {
		return "none yet"
	}
	return fmt.Sprintf("%s · %s · %s · %s", stamp(l.EndedAt), count(l.Commits, "new commit"), count(l.Repos, "repo"), count(l.Found, "finding"))
}

func (v *CardView) nextLine() string {
	switch {
	case !v.Ready:
		return "this iamhero has no GitHub App set up, so it cannot read a repo"
	case !v.Scan.On():
		return "off"
	case v.Scan.Last == nil:
		return "within 10 minutes; it only notes where each repo stands"
	}
	return stamp(v.Scan.Next()) + " · every " + count(v.Scan.EveryDays, "day")
}

func count(n int, what string) string {
	if n != 1 {
		what += "s"
	}
	return strconv.Itoa(n) + " " + what
}

func (v *CardView) more() string {
	if v.Total <= len(v.Findings) {
		return ""
	}
	return fmt.Sprintf("the newest %d of %d", len(v.Findings), v.Total)
}

func short(sha string) string { return sha[:min(8, len(sha))] }

func compareURL(p *model.Problem) string {
	return "https://github.com/" + escapePath(p.Repo) + "/compare/" + url.PathEscape(p.From) + "..." + url.PathEscape(p.Head)
}

func lineURL(f *model.Finding) string { return f.LineURL() }

func escapePath(p string) string { return model.EscapePath(p) }

// SettingsView is the settings page.
type SettingsView struct {
	ProjectID, ProjectName string
	// Days is what the field shows; "" = off.
	Days string
	// Models: a model reads too.
	Models        bool
	Version       int
	Ready, CanAsk bool
	Error         string
	BadDays       bool // the error is about Days
	Saved         bool
}

func (v *SettingsView) savedAs() string {
	if v.Days == "" && v.Models {
		return "off; a model reads too once it is on"
	}
	if v.Days == "" {
		return "off"
	}
	often := "every " + v.Days + " days"
	if v.Days == "1" {
		often = "every day"
	}
	if v.Models && !v.CanAsk {
		return often + ", without a model until there is a key"
	}
	if v.Models {
		return often + ", with a model"
	}
	return often
}
