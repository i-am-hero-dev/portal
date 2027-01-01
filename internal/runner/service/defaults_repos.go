package service

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/runner/storage"
	"iamhero.dev/internal/runner/tags"
	"iamhero.dev/pkg/errx"
)

// ProjectRepos lists each project's confirmed repos by project key, for the
// form's repo choice, and which of those on GitHub the caller added. A project whose
// repos cannot be listed fails the page: an empty choice would look like "no
// repos".
func (d *RunDefaults) ProjectRepos(ctx context.Context) (all, mine map[string][]string, err error) {
	all, mine = map[string][]string{}, map[string][]string{}
	if d.routes == nil {
		return all, mine, nil
	}
	ps, err := d.projects.List(ctx)
	if err != nil {
		return nil, nil, err
	}
	for _, p := range ps {
		list, err := d.routes.ListRoutes(ctx, p.ID.Hex())
		if err != nil {
			return nil, nil, fmt.Errorf("list project repos: %w", err)
		}
		for i := range list.Routes {
			r := &list.Routes[i]
			if r.Kind != agentmodel.RouteGitRemote || r.IsPending() {
				continue
			}
			name := strings.ToLower(tags.RepoName(r.Pattern))
			all[p.Key] = append(all[p.Key], name)
			if _, github := gitHubRepo(r.Pattern); github && r.AddedBy != "" && r.AddedBy == caller(ctx) {
				mine[p.Key] = append(mine[p.Key], name)
			}
		}
	}
	return all, mine, nil
}

// gitHubRepo is the owner/name of a git remote on GitHub, lowercase.
func gitHubRepo(remote string) (string, bool) {
	return strings.CutPrefix(strings.ToLower(remote), "github.com/")
}

// RepoLeaves takes back everybody's word that others may use their GitHub
// connection in a repo (its git remote) that is about to leave the project.
// Otherwise it would hold again when another member adds the repo back.
func (d *RunDefaults) RepoLeaves(ctx context.Context, projectID bson.ObjectID, remote string) error {
	repo, ok := gitHubRepo(remote)
	if !ok {
		return nil // a repo of that name on GitHub may stay
	}
	for range saveTries {
		old, err := d.store.ForProject(ctx, projectID)
		if errors.Is(err, storage.ErrNoRunDefault) {
			return nil
		}
		if err != nil {
			return err
		}
		next := old.WithoutLent(repo)
		if next == nil {
			return nil
		}
		if next.Empty() {
			err = d.store.Delete(ctx, old)
		} else {
			err = d.store.Replace(ctx, next, old)
		}
		if !errors.Is(err, storage.ErrDefaultChanged) {
			return err
		}
	}
	return errx.Conflict("somebody else is saving this project's run defaults; try again")
}
