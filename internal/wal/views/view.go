// Package views renders the project WAL page: a feed of entries with a
// filter. Entry titles, bodies and author names are written by agents and
// are untrusted: titles and names reach the page through templ escaping, and
// the markdown body only through pkg/markdown (no raw HTML, no javascript:
// links).
package views

import (
	"html"
	"html/template"
	"net/url"
	"strconv"
	"strings"

	"iamhero.dev/internal/wal/model"
	"iamhero.dev/pkg/markdown"
)

// TaskLink is a task key of an entry, linked to the task.
type TaskLink struct {
	Key string
	URL string
}

// CommitLink is a commit of an entry; URL is empty when the project has no
// single GitHub repo to link to.
type CommitLink struct {
	Short string
	URL   string
}

// EntryView is one entry, ready to draw.
type EntryView struct {
	ID string
	// Clock is HH:MM (UTC); Full is the timestamp for the tooltip; ISO is
	// the machine-readable value of the <time> element.
	Clock, Full, ISO string
	// Day is set on the first entry of a calendar day (UTC): the date
	// separator above it.
	Day       string
	Kind      string
	KindClass string
	Title     string
	Author    string
	// Body is markdown rendered by pkg/markdown; it is the only HTML in the
	// view and is safe to print as is.
	Body    template.HTML
	Tasks   []TaskLink
	Commits []CommitLink
}

// Filter is what the form asked for.
type Filter struct {
	Kind, Task, Query string
}

// Active reports whether any filter is set.
func (f Filter) Active() bool { return f.Kind != "" || f.Task != "" || f.Query != "" }

// PageData is everything the WAL page shows.
type PageData struct {
	ProjectID, ProjectKey, ProjectName string
	Entries                            []EntryView
	Filter                             Filter
	// Before is the entry id this page starts after; empty on the newest page.
	Before string
	// Older is the id to pass as before for the next, older page; empty on
	// the last page.
	Older string
	// Problem is set when the filter was refused (a bad task key): the page
	// says so instead of showing an empty feed.
	Problem string
}

// kindClass maps a kind to its chip colour.
func kindClass(k model.Kind) string {
	switch k {
	case model.KindResult:
		return "t-c-green"
	case model.KindDecision:
		return "t-c-yellow"
	case model.KindLive:
		return "t-c-blue"
	}
	return "t-s-out"
}

// NewEntries turns stored entries (newest first) into rows. commitBase is the
// commit URL prefix of the project's one GitHub repo ("" = no links).
func NewEntries(entries []model.Entry, commitBase string) []EntryView {
	out := make([]EntryView, 0, len(entries))
	day := ""
	for i := range entries {
		e := &entries[i]
		at := e.CreatedAt.UTC()
		v := EntryView{
			ID: e.ID.Hex(), Clock: at.Format("15:04"), Full: at.Format("2006-01-02 15:04:05") + " UTC",
			ISO: at.Format("2006-01-02T15:04:05Z"), Kind: string(e.Kind), KindClass: kindClass(e.Kind),
			Title: e.Title, Author: e.Author, Body: renderBody(e.Body),
		}
		if date := at.Format("2006-01-02"); date != day {
			day, v.Day = date, date
		}
		for _, k := range e.TaskKeys {
			v.Tasks = append(v.Tasks, TaskLink{Key: k, URL: "/t/" + url.PathEscape(k)})
		}
		for _, sha := range e.Commits {
			c := CommitLink{Short: sha[:min(8, len(sha))]}
			if commitBase != "" {
				c.URL = commitBase + sha
			}
			v.Commits = append(v.Commits, c)
		}
		out = append(out, v)
	}
	return out
}

// renderBody renders the markdown body; when rendering fails it falls back to
// the escaped text, never the raw text.
func renderBody(md string) template.HTML {
	if strings.TrimSpace(md) == "" {
		return ""
	}
	out, err := markdown.RenderToHTML(md)
	if err != nil {
		return template.HTML(html.EscapeString(md)) //nolint:gosec // escaped
	}
	return out
}

// Base is the URL of the page.
func (d *PageData) Base() string { return "/projects/" + d.ProjectID + "/wal" }

// query is the filter as a query string, with the page start when asked.
func (d *PageData) query(before string) string {
	v := url.Values{}
	if d.Filter.Kind != "" {
		v.Set("kind", d.Filter.Kind)
	}
	if d.Filter.Task != "" {
		v.Set("task", d.Filter.Task)
	}
	if d.Filter.Query != "" {
		v.Set("q", d.Filter.Query)
	}
	if before != "" {
		v.Set("before", before)
	}
	if len(v) == 0 {
		return ""
	}
	return "?" + v.Encode()
}

// FeedURL is the live part's refresh: the same filter and the same page.
func (d *PageData) FeedURL() string { return d.Base() + "/feed" + d.query(d.Before) }

// OlderURL is the link to the next, older page.
func (d *PageData) OlderURL() string { return d.Base() + d.query(d.Older) }

// NewestURL is the link back to the newest page with the same filter.
func (d *PageData) NewestURL() string { return d.Base() + d.query("") }

// Triggers wakes the feed on the freshness dot, on the push of this project's
// WAL, on the plain "wal-entry" the page fires once after the stream comes
// back, and on the slow poll while the stream is down. An older page does not
// move: new entries are above it, so it would only jump.
func (d *PageData) Triggers() string {
	if d.Before != "" {
		return "fresh-refresh"
	}
	return "fresh-refresh, wal-entry-" + d.ProjectKey + " from:body, wal-entry from:body, poll-offline-5m from:body"
}

// CountText is the entry count in the header.
func (d *PageData) CountText() string {
	n := strconv.Itoa(len(d.Entries))
	if d.Older != "" {
		return n + " shown"
	}
	return n + " entries"
}
