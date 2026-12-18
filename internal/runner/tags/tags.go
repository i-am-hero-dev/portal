// Package tags holds the task tags that decide what an agent run gets
// (HERO-164):
//
//   - `agent` (a context): an agent may do this task on its own. Without it
//     the task has no Run button and the hub never leases it. It is apart
//     from `computer` ("I do it myself at the computer").
//   - `repo:<owner>/<name>` (key:value, one or more): the repos the run
//     prepares; the value must be one of the project's repos. No repo = a
//     scratch folder.
package tags

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"iamhero.dev/internal/agentevent"
	agentmodel "iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/task"
	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/pkg/errx"
)

// Tag keys.
const (
	Agent = "agent"
	Repo  = "repo"
)

// IsAgentTask reports whether the task carries the agent context (the key
// itself or a nested one such as agent/heavy).
func IsAgentTask(t *taskmodel.Task) bool {
	for _, tg := range t.Tags {
		if taskmodel.TagWithin(tg.Key, Agent) {
			return true
		}
	}
	return false
}

// Repos returns the task's repo: values in order, lowercased. NewTagPair
// keeps the value's case but RepoChecker and GitHub repo names compare
// case-insensitively, so every consumer (run, push token, delivery) gets one
// canonical form (HERO-212).
func Repos(t *taskmodel.Task) []string {
	var out []string
	for _, tg := range t.Tags {
		if tg.Key == Repo && tg.Value != "" {
			out = append(out, strings.ToLower(tg.Value))
		}
	}
	return out
}

// RepoChecker implements task.TagChecker for repo: with the project's git
// remote rules (the list MCP list_project_repos shows).
type RepoChecker struct {
	Routes agentevent.Routes
	// Templates checks template: values (HERO-286); nil = not checked.
	Templates TemplateLister
}

var _ task.TagChecker = RepoChecker{}

// CheckTag refuses repo: values that are not one of the project's repos,
// and template: values that name no template.
func (c RepoChecker) CheckTag(ctx context.Context, t *taskmodel.Task, tag taskmodel.TagPair) error {
	if tag.Key == Template {
		return checkTemplateTag(ctx, c.Templates, ProjectOf(t.Key), tag)
	}
	if tag.Key != Repo {
		return nil
	}
	if tag.Value == "" {
		return errx.Validation("repo: needs a value, the repo as owner/name, e.g. repo:tggo/iamhero.dev")
	}
	names, pending, err := ProjectRepoSets(ctx, c.Routes, t.ProjectID.Hex())
	if err != nil {
		return err
	}
	if slices.Contains(names, strings.ToLower(tag.Value)) {
		return nil
	}
	if slices.Contains(pending, strings.ToLower(tag.Value)) {
		return PendingError(tag.Value)
	}
	if len(names) == 0 {
		return errx.Validation("repo:" + tag.Value + " is not a repo of this project: the project has no repos yet (add one with add_repo or on the project page)")
	}
	return errx.Validation("repo:" + tag.Value + " is not a repo of this project; its repos: " + strings.Join(names, ", "))
}

// RouteLister is the part of agentevent.Routes that lists a project's rules.
type RouteLister interface {
	ListRoutes(ctx context.Context, projectID string) (*agentevent.RouteList, error)
}

// ProjectRepos returns the project's confirmed repos in tag-value form
// (lowercase owner/name): its git remote rules. Run start and push-token
// minting use it to re-check repo: tags against today's rules (HERO-212).
// A repo proposed through an API token and not yet confirmed is not one of
// them (HERO-271).
func ProjectRepos(ctx context.Context, routes RouteLister, projectID string) ([]string, error) {
	confirmed, _, err := ProjectRepoSets(ctx, routes, projectID)
	return confirmed, err
}

// ProjectRepoSets returns the project's confirmed and its pending repos
// separately, so a caller can tell "not a repo of this project" from "waits
// for the owner's confirmation" (HERO-271).
func ProjectRepoSets(ctx context.Context, routes RouteLister, projectID string) (confirmed, pending []string, err error) {
	list, err := routes.ListRoutes(ctx, projectID)
	if err != nil {
		return nil, nil, fmt.Errorf("list project repos: %w", err)
	}
	for i := range list.Routes {
		r := &list.Routes[i]
		if r.Kind != agentmodel.RouteGitRemote {
			continue
		}
		name := strings.ToLower(RepoName(r.Pattern))
		if r.IsPending() {
			pending = append(pending, name)
		} else {
			confirmed = append(confirmed, name)
		}
	}
	return confirmed, pending, nil
}

// RepoChoice is the answer of EffectiveRepo.
type RepoChoice struct {
	// Repo is the project's repo, "" when it has none.
	Repo string
	// Several lists the confirmed repos (sorted) when there are several and no
	// default, so a caller can name them.
	Several []string
	// DefaultPending / DefaultGone say why a set default repo was not used: it
	// is still waiting for the owner's confirmation, or it is no longer a repo
	// of the project (remove_repo).
	DefaultPending, DefaultGone bool
}

// EffectiveRepo is the one rule for "which repo does this project have", for
// runs and for the task tiers: the default repo when one is set AND it is
// still a confirmed repo of the project, else (no default) the project's only
// confirmed repo, else none. Several confirmed repos with no default have no
// repo. A pending repo never counts, and a default that was removed or is
// still pending gives no repo (the choice says which) instead of being used.
func EffectiveRepo(ctx context.Context, routes RouteLister, projectID, defaultRepo string) (RepoChoice, error) {
	confirmed, pending, err := ProjectRepoSets(ctx, routes, projectID)
	if err != nil {
		return RepoChoice{}, err
	}
	if def := strings.ToLower(defaultRepo); def != "" {
		switch {
		case slices.Contains(confirmed, def):
			return RepoChoice{Repo: def}, nil
		case slices.Contains(pending, def):
			return RepoChoice{DefaultPending: true}, nil
		}
		return RepoChoice{DefaultGone: true}, nil
	}
	switch len(confirmed) {
	case 0:
		return RepoChoice{}, nil
	case 1:
		return RepoChoice{Repo: confirmed[0]}, nil
	}
	slices.Sort(confirmed)
	return RepoChoice{Several: confirmed}, nil
}

// PendingError is the refusal for a repo that was proposed but not yet
// confirmed by the owner.
func PendingError(repo string) error {
	return errx.Validation("repo " + repo + " waits for the owner's confirmation")
}

// RepoName turns a normalised remote ("github.com/tggo/iamhero.dev") into
// the tag value form ("tggo/iamhero.dev"): the path after the host.
func RepoName(pattern string) string {
	_, path, ok := strings.Cut(pattern, "/")
	if !ok {
		return pattern
	}
	return path
}
