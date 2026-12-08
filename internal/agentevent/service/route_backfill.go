package service

import (
	"context"
	"fmt"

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
	for i := range events {
		ev := &events[i]
		remote, branch := gitContext(ev.Payload)
		if r := model.MatchRoute(routes, ev.Cwd, remote); r == nil || r.ID != added.ID || !ev.AllowsArea(added.Area) {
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
	}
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

// gitContext reads the git remote and branch the hook script put under
// payload._iamhero. Both are "" when absent. A nested document decodes as
// bson.M or bson.D depending on the driver path, so both are handled.
func gitContext(payload bson.M) (remote, branch string) {
	var fields bson.M
	switch v := payload["_iamhero"].(type) {
	case bson.M:
		fields = v
	case bson.D:
		fields = bson.M{}
		for _, e := range v {
			fields[e.Key] = e.Value
		}
	}
	remote, _ = fields["git_remote"].(string)
	branch, _ = fields["git_branch"].(string)
	return remote, branch
}
