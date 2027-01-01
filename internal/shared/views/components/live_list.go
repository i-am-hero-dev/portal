package components

import (
	"fmt"
	"time"

	"github.com/a-h/templ"
)

// LiveList is what an element with this id needs to follow the settings lists
// named (live.ListRunners, ...): it fetches url and takes its own content from
// the answer. Forms, notices and values shown once stay outside the element, so
// a refresh cannot drop them. heading is the id that gets the focus when the row
// that had it is gone. data-live-list: the list waits for a request of its own
// rows, and failures show above it (static/js). aria-live is off: a refresh nobody asked for is
// not read aloud.
func LiveList(id, heading, url string, lists ...string) templ.Attributes {
	trigger := "fresh-refresh, settings-list from:body, poll-offline-5m from:body"
	for _, l := range lists {
		trigger += ", settings-list-" + l + " from:body"
	}
	return templ.Attributes{
		"id": id, "hx-get": url, "hx-trigger": trigger, "hx-target": "this",
		"hx-select": "#" + id + " > *", "hx-swap": "innerHTML",
		"hx-disinherit": "hx-select hx-select-oob hx-target hx-swap", "data-live-list": true,
		"data-fresh-part": "#" + id, "data-keep-focus": true, "data-keep-place": true, "data-focus-fallback": heading, "aria-live": "off",
	}
}

// RecheckAttrs make a hidden child of a LiveList refresh it once after d: a
// machine that goes offline sends nothing, so only time tells.
func RecheckAttrs(id, url string, d time.Duration) templ.Attributes {
	return templ.Attributes{
		"hidden": true, "hx-get": url, "hx-trigger": fmt.Sprintf("load delay:%ds", int(d.Seconds())+1),
		"hx-target": "#" + id, "hx-select": "#" + id + " > *", "hx-swap": "innerHTML",
	}
}
