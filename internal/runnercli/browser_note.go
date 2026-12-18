package runnercli

import (
	"fmt"
	"strings"
)

// browserNote tells the agent about the browser check (HERO-303). A repo
// whose run.yaml has a browser block is checked in a browser after the
// agent stops, and the agent is told so. A repo without one gets the
// request to find how its app starts and write it down: the block is read
// from the default branch, so it works from the run after the merge, and
// no later run has to look again.
func browserNote(repos []string, rcs []*Recipe) string {
	if len(repos) == 0 {
		return ""
	}
	var checked []string
	for _, rc := range rcs {
		if rc != nil && rc.Verify != nil && rc.Verify.Browser != nil {
			b := rc.Verify.Browser
			pages := b.Pages
			if len(pages) == 0 {
				pages = []string{"/"}
			}
			checked = append(checked, strings.Join(pages, " "))
		}
	}
	if len(checked) > 0 {
		return fmt.Sprintf("\n\nAfter you stop, the runner starts the app and checks these pages in a browser at 390 and 1300 px wide, light and dark: %s. Sideways scroll on a phone, small touch targets, console errors, 5xx and accessibility problems come back to you as a next try.", strings.Join(checked, "; "))
	}
	return "\n\nIf your change touches a web UI: the repo's .iamhero/run.yaml has no verify.browser block yet, so nobody checks the pages in a browser. Find how the app starts with one command and add the block in your commit, for example:\n" +
		"verify:\n  browser:\n    start: <one command that serves the app on 0.0.0.0>\n    port: <port>\n    ready: <a path that answers once it is up>\n    pages: [<the pages you changed>]\n" +
		"The command runs in the repo's verify image with no network, from the repo root. A repo that needs a database can name its own compose file instead (compose: <file>, service: <name>). The block works from the first run after your pull request is merged."
}
