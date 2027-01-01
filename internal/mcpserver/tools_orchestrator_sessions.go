package mcpserver

import (
	"slices"
	"time"

	"iamhero.dev/internal/orchestrator"
	"iamhero.dev/internal/orchestrator/model"
	"iamhero.dev/pkg/utc"
)

// ListedSessions fills out with the sessions that the settings page shows.
func ListedSessions(out *OrchestratorOut, set *model.Settings, open []orchestrator.Session) {
	now := utc.Now()
	add := func(o orchestrator.Session) {
		if o.Expired(now) {
			return
		}
		use := set.Use(o.ID)
		v := OrchestratorSession{SessionID: o.ID, Name: o.Name, Machine: o.Machine, Use: use, Ended: o.Ended}
		if !o.GoneSince.IsZero() {
			v.GoneSince = o.GoneSince.UTC().Format(time.RFC3339)
		}
		if o.Unused() {
			v.NotUsed = "its key takes no tasks and gives no verdicts"
			if o.KeyRole != "" {
				v.NotUsed = o.KeyRole + " key"
			}
		}
		if use == "" || o.Refuses(use) {
			v.Use = useNone
		}
		out.Sessions = append(out.Sessions, v)
	}
	for _, o := range open {
		add(o)
	}
	for _, id := range slices.Concat(set.Sessions, set.Reviewers) {
		if !slices.ContainsFunc(open, func(o orchestrator.Session) bool { return o.ID == id }) {
			add(orchestrator.Session{ID: id, Ended: true})
		}
	}
}
