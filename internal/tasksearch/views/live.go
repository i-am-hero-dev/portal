package views

import (
	"net/url"

	"github.com/a-h/templ"
)

// live makes the results of q follow what changes in the tasks. The field is
// outside, so a refresh never touches what is typed; a result with the keyboard
// focus holds it. The whole element is replaced, with its status region: a region
// that is new on the page is not read out, so a screen reader does not hear the
// list again after every change of any task.
func live(q string) templ.Attributes {
	if q == "" {
		return nil
	}
	return templ.Attributes{
		"hx-get":          "/search?q=" + url.QueryEscape(q),
		"hx-trigger":      "gtd-changed from:body delay:2s, fresh-refresh, poll-offline-5m from:body",
		"data-skip-while": "gtd-changed|any|#" + PageResultsID + " :focus",
		"hx-select":       "#" + PageResultsID,
		"hx-target":       "this",
		"hx-swap":         "outerHTML",
		"hx-disinherit":   "*",
		"data-lazy-fail":  "Couldn't refresh the results",
	}
}
