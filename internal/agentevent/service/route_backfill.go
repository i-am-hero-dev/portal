package service

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"iamhero.dev/pkg/taskkey"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
)

// backfill links unlinked events of the last 30 days that the new rule
// catches. All rules take part in the matching, so an event that a more
// specific rule owns is left to that rule. Events are grouped by task (from
// the branch name) so one update serves many events.
func (s *RouteService) backfill(ctx context.Context, added *model.Route) (int, error) {
	routes, err := s.cfg.Storage.ListRoutes(ctx)
	if err != nil {
		return 0, err
	}
	events, err := s.cfg.Storage.UnroutedEvents(ctx, s.nowFn().Add(-agentevent.BackfillWindow), agentevent.MaxBackfillEvents)
	if err != nil {
		return 0, err
	}
	tasks := map[string]*model.Binding{} // branch task key -> resolved task (nil: none)
	groups := map[string][]bson.ObjectID{}
	links := map[string]model.EventLink{}
	sessions := map[string]bool{}
	for i := range events {
		ev := &events[i]
		place, branch := eventPlace(ev)
		if r := model.MatchRoute(routes, place); r == nil || r.ID != added.ID || !ev.AllowsArea(added.Area) {
			continue // another rule owns it, or its token may not see this project
		}
		link := model.EventLink{ProjectID: added.ProjectID, ProjectKey: added.ProjectKey}
		if key := taskkey.First(branch, added.ProjectKey); key != "" {
			b, seen := tasks[key]
			if !seen {
				b = s.resolveTask(ctx, key)
				tasks[key] = b
			}
			if b != nil {
				link.TaskID, link.TaskKey = &b.TaskID, b.TaskKey
			}
		}
		groups[link.TaskKey] = append(groups[link.TaskKey], ev.ID)
		links[link.TaskKey] = link
		sessions[ev.SessionID] = true
	}
	if len(sessions) == 0 {
		return 0, nil
	}
	total, err := s.linkGroups(ctx, groups, links)
	// Also after a failed link: the events linked before it count.
	if cerr := s.cfg.Storage.RecountSessions(ctx, added.ProjectID, slices.Collect(maps.Keys(sessions))); cerr != nil {
		err = errors.Join(err, cerr)
	}
	return total, err
}

// linkGroups links each group of events and returns how many were linked.
func (s *RouteService) linkGroups(ctx context.Context, groups map[string][]bson.ObjectID, links map[string]model.EventLink) (int, error) {
	total := 0
	for taskKey, ids := range groups {
		for len(ids) > 0 { // $in lists stay a sane size
			n := min(len(ids), 1000)
			changed, err := s.cfg.Storage.LinkEvents(ctx, ids[:n], links[taskKey])
			if err != nil {
				return total, fmt.Errorf("link events: %w", err)
			}
			total += int(changed)
			ids = ids[n:]
		}
	}
	return total, nil
}

// resolveTask finds a task by key; a missing task or one outside the token's
// areas is simply not linked.
func (s *RouteService) resolveTask(ctx context.Context, key string) *model.Binding {
	t, err := s.cfg.Tasks.GetByKey(ctx, key)
	if err != nil {
		return nil
	}
	return &model.Binding{TaskID: t.ID, TaskKey: t.Key}
}

// eventPlace reads where the event's session worked: its folder, and the git
// context and branch the hook script added. What is absent is "".
func eventPlace(ev *model.Event) (p model.Place, branch string) {
	fields := ev.HookContext()
	p.Cwd = ev.Cwd
	p.GitRemote, _ = fields["git_remote"].(string)
	p.StartDir, _ = fields["start_dir"].(string)
	p.RepoRoot, _ = fields["repo_root"].(string)
	return p, ev.GitBranch()
}
