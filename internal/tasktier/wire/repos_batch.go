package wire

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/internal/tasktier"
)

var _ tasktier.RepoBatch = projectRepos{}

// ProjectReposFor is ProjectRepo for many projects with two queries in all.
func (d projectRepos) ProjectReposFor(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]string, error) {
	choices, err := d.choicesFor(ctx, projectIDs)
	if err != nil {
		return nil, err
	}
	out := make(map[bson.ObjectID]string, len(choices))
	for id := range choices {
		out[id] = choices[id].Repo
	}
	return out, nil
}

// choice is the answer of the rule for a project, with what it was made from.
type choice struct {
	tags.RepoChoice
	Default   string   // the default repo that is set, "" = none
	Confirmed []string // the confirmed repos, lower-case
}

// choicesFor reads the run defaults of the set and the tenant's routes once and
// hands them to the same rule (tags.EffectiveRepo) one project at a time.
func (d projectRepos) choicesFor(ctx context.Context, projectIDs []bson.ObjectID) (map[bson.ObjectID]choice, error) {
	defaults, err := d.store.ForProjects(ctx, projectIDs)
	if err != nil {
		return nil, fmt.Errorf("run defaults: %w", err)
	}
	routes, err := d.allRoutes(ctx)
	if err != nil {
		return nil, fmt.Errorf("project routes: %w", err)
	}
	byProject := map[string]*agentevent.RouteList{}
	for i := range routes {
		pid := routes[i].ProjectID.Hex()
		if byProject[pid] == nil {
			byProject[pid] = &agentevent.RouteList{}
		}
		byProject[pid].Routes = append(byProject[pid].Routes, routes[i])
	}
	out := make(map[bson.ObjectID]choice, len(projectIDs))
	for _, id := range projectIDs {
		def := ""
		if row := defaults[id]; row != nil {
			def = row.DefaultRepo
		}
		list := byProject[id.Hex()]
		if list == nil {
			list = &agentevent.RouteList{}
		}
		c, err := tags.EffectiveRepo(ctx, fixedRoutes{list}, id.Hex(), def)
		if err != nil {
			return nil, fmt.Errorf("project repo: %w", err)
		}
		confirmed, err := tags.ProjectRepos(ctx, fixedRoutes{list}, id.Hex())
		if err != nil {
			return nil, fmt.Errorf("confirmed repos: %w", err)
		}
		out[id] = choice{RepoChoice: c, Default: def, Confirmed: confirmed}
	}
	return out, nil
}

// fixedRoutes answers ListRoutes from a list already read.
type fixedRoutes struct{ list *agentevent.RouteList }

func (f fixedRoutes) ListRoutes(context.Context, string) (*agentevent.RouteList, error) {
	return f.list, nil
}
