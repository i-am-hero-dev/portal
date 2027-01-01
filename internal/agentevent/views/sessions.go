package views

import (
	"net/url"
	"strings"
	"time"

	"iamhero.dev/internal/agentevent/model"
)

// SessionsView is the data of the project's "agent sessions" panel.
type SessionsView struct {
	// ProjectID and ProjectKey come from the parsed project; safe in URLs.
	ProjectID  string
	ProjectKey string
	Sessions   []model.ProjectSession
	// Known holds what iamhero knows of a session by its id: name and state.
	Known map[string]AllSessionRow
	// Recent are the sessions of the last hour, as of Now.
	Recent []RecentLine
	Now    time.Time
}

// url is the panel's own address, for its refresh.
func (v SessionsView) url() string { return "/projects/" + v.ProjectID + "/agent-sessions" }

// shortSession is a part of a session id that tells sessions apart on one page:
// the first 8 characters, or the last 8 when the id starts with what others share.
// The id of a Codex or Pi session starts with the name of the program, and that of
// a Codex one goes on with the time, alike for all that started within a minute
// (UUID version 7).
func shortSession(id string) string {
	const n = 8
	program := ""
	for _, p := range []string{"codex", "pi"} {
		if rest, ok := strings.CutPrefix(id, p+"-"); ok {
			program, id = p+" ", rest
			break
		}
	}
	timed := len(id) == 36 && id[14] == '7'
	switch {
	case len(id) <= n:
		return program + id
	case program != "" || timed:
		return program + "…" + id[len(id)-n:]
	}
	return id[:n]
}

// openURL is the Sessions page, narrowed to the project, with the line open.
func (v SessionsView) openURL(id string) string {
	return v.allURL() + "&s=" + url.QueryEscape(id)
}

func (v SessionsView) allURL() string { return "/sessions?project=" + url.QueryEscape(v.ProjectKey) }
