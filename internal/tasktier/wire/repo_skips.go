package wire

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/tenant"
)

// Skipped says, one line per project, why a deploy of repo is not the production
// of a project that has repo confirmed: a project releases one repo, the one
// ListTenant names. It answers for the projects of ctx's tenant that the caller
// may see.
func (u *RepoUses) Skipped(ctx context.Context, repo string) ([]string, error) {
	repo = strings.ToLower(strings.TrimSpace(repo))
	all, err := u.projects.ListAllProjects(ctx)
	if err != nil {
		return nil, fmt.Errorf("list projects: %w", err)
	}
	keys, ids := map[bson.ObjectID]string{}, []bson.ObjectID{}
	for _, p := range all {
		if p.TenantID == tenant.MustGet(ctx) && visible(ctx, p) {
			keys[p.ID], ids = p.Key, append(ids, p.ID)
		}
	}
	choices, err := u.repos.choicesFor(ctx, ids)
	if err != nil {
		return nil, err
	}
	var out []string
	for id := range choices {
		c := choices[id]
		if c.Repo != repo && slices.Contains(c.Confirmed, repo) {
			out = append(out, whyNot(keys[id], repo, &c))
		}
	}
	slices.Sort(out)
	return out, nil
}

func visible(ctx context.Context, p *projectmodel.Project) bool {
	sc := areascope.From(ctx)
	return sc == nil || slices.Contains(sc.ProjectIDs, p.ID)
}

func whyNot(key, repo string, c *choice) string {
	const where = " in Settings → Runners, run defaults"
	switch {
	case c.Repo != "":
		return key + " releases its default repo " + c.Repo + ", not " + repo
	case c.DefaultPending:
		return key + " has the default repo " + c.Default + ", which waits for the owner's confirmation"
	case c.DefaultGone:
		return key + " has the default repo " + c.Default + ", which is no longer one of its repos: set another" + where
	}
	return key + " has several repos and no default: set one" + where
}
