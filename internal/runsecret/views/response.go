// Package views renders the Run secrets page of a project (HERO-166).
package views

import (
	"net/url"

	"iamhero.dev/internal/runsecret/service"
)

// PageData is the page: the overview, an optional notice after a save and
// the skipped runners of that save. It holds names and set/unset flags only;
// no value ever reaches a view.
type PageData struct {
	Overview *service.Overview
	Notice   string
	// Warn is a notice that needs attention: some runner got nothing, so
	// runs on it that need the key will fail.
	Warn string
}

// clearURL is the path that clears one secret. The name was validated on
// entry; PathEscape keeps the URL right even for a name from the database
// that somehow was not.
func clearURL(projectID, name string) string {
	return "/projects/" + url.PathEscape(projectID) + "/settings/secrets/" + url.PathEscape(name) + "/clear"
}

// formURL is where the add form posts.
func formURL(projectID string) string {
	return "/projects/" + url.PathEscape(projectID) + "/settings/secrets"
}

// projectURL is the project page, for the breadcrumb.
func projectURL(projectID string) string { return "/projects/" + url.PathEscape(projectID) }

// setWord is the chip text of a per-runner state.
func setWord(set bool) string {
	if set {
		return "set"
	}
	return "unset"
}

// setClass colours it: a quiet outline for set, amber for unset (an unset runner fails
// a run that needs the key).
func setClass(set bool) string {
	if set {
		return "t-s-out"
	}
	return "t-s-amber"
}
