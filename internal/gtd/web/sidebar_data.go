package web

import (
	"context"

	"iamhero.dev/internal/apps/assets/layouts"
	"iamhero.dev/internal/gtd"
	"iamhero.dev/pkg/areascope"
)

// navData is the part of the sidebar that follows the tasks and projects:
// the views with their badges, the contexts, the project rows with their
// progress. Perspectives and the current-page marks are added by the caller.
// The page draws it and the "counts" event carries the same numbers, so both
// come from this one function.
func (h *Handler) navData(ctx context.Context, sd *gtd.SidebarData, counts *NavCounts) layouts.SidebarData {
	snap := sd.Snapshot
	focus := areascope.Focus(ctx)
	data := layouts.SidebarData{
		Main:     layouts.MainLinks(snap.Index.Counts(), counts.Inbox, counts.Review),
		Settings: layouts.SettingsLinksFor(ctx),
		Areas:    layouts.GroupByArea(sd.All, focus),
		Focus:    focus,
	}
	data.Main = h.withQuestions(ctx, data.Main)
	if len(data.Areas) == 0 {
		data.Projects = layouts.ActiveProjectLinks(sd.All)
	}
	data.Contexts, data.ContextsMore = contextLinks(snap)
	progress := map[string]layouts.Progress{}
	for id, p := range snap.Index.ProjectProgress() {
		progress[id] = layouts.Progress{Open: p.Open, Done: p.Done}
	}
	data.ApplyProgress(progress)
	return data
}
