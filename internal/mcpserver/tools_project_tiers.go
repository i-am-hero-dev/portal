package mcpserver

import (
	"context"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	taskmodel "iamhero.dev/internal/task/model"
	"iamhero.dev/internal/tasktier"
	"iamhero.dev/pkg/logctx"
)

// TierSets resolves which task tier set is in force for a project. The tier
// service implements it; without it get_project simply has no task_tiers.
type TierSets interface {
	Active(ctx context.Context, projectID bson.ObjectID) (tasktier.Active, error)
	// TaskViews resolves the tier of each task (get_task, the list filter).
	TaskViews(ctx context.Context, tasks []*taskmodel.Task) ([]tasktier.TaskView, error)
}

// WithTierSets lets get_project report the project's task tier set.
func (s *Server) WithTierSets(t TierSets) *Server {
	s.tiers = t
	return s
}

// PredictionReasons says why a task has no predicted tier; "" = not known.
type PredictionReasons interface {
	WhyNone(ctx context.Context, taskID string) (string, error)
}

// WithPredictionReasons lets get_task say why a task has no predicted tier.
func (s *Server) WithPredictionReasons(r PredictionReasons) *Server {
	s.noTier = r
	return s
}

// TaskTierOut is one tier of the set in force.
type TaskTierOut struct {
	Name        string   `json:"name"`
	Describe    string   `json:"describe,omitempty"`
	Paths       []string `json:"paths,omitempty"`
	WholeDiff   bool     `json:"whole_diff,omitempty"`
	Split       bool     `json:"split"`
	Automerge   bool     `json:"automerge"`
	PersonCheck bool     `json:"person_check"`
	Unmatched   string   `json:"unmatched,omitempty"`
	NoArchitect bool     `json:"no_architect"`
	// Tests is the command to run before a hand-over: "" = none needed, left
	// out = the set does not say.
	Tests *string `json:"tests,omitempty"`
	// TestsCover names the tiers whose tests this command runs too.
	TestsCover []string `json:"tests_cover,omitempty"`
	// Reactions are the extra reviews the tier asks for.
	Reactions []tasktier.Reaction `json:"reactions,omitempty"`
	// Checks are what a merge of the tier waits for besides its reviews and the checks
	// of the pull request.
	Checks []string `json:"checks,omitempty"`
}

// TaskTiersOut is the task tier set in force for a project, where it came
// from and its version, as get_project returns it.
type TaskTiersOut struct {
	// Source is user, project, repo or unavailable (a repo file exists but
	// has never been valid or readable, or was not read yet: no set is in force).
	Source string `json:"source"`
	// Repo and SHA name the tier.yaml that was read, when Source is repo.
	Repo string `json:"repo,omitempty"`
	SHA  string `json:"sha,omitempty"`
	// Version is a content hash of the tiers: equal tiers, equal version.
	Version string `json:"version,omitempty"`
	// Stale: the repo file could not be read or is invalid now, so the tiers
	// are its last valid read.
	Stale  bool     `json:"stale,omitempty"`
	Issues []string `json:"issues,omitempty"`
	// Problem is the read error or a note that the set could not be resolved.
	Problem string `json:"problem,omitempty"`
	// Gates is the project's "tier gates" switch. It is stored but nothing
	// enforces it yet.
	Gates bool          `json:"gates"`
	Tiers []TaskTierOut `json:"tiers"`
}

// taskTiers resolves the set for p. A failure is reported inside the answer
// (source unavailable) instead of failing get_project, which agents call
// before everything else.
func (s *Server) taskTiers(ctx context.Context, projectID bson.ObjectID) *TaskTiersOut {
	if s.tiers == nil {
		return nil
	}
	a, err := s.tiers.Active(ctx, projectID)
	if err != nil {
		logctx.L(ctx, s.cfg.Logger).Warn("resolve task tier set", zap.String("project", projectID.Hex()), zap.Error(err))
		return &TaskTiersOut{Source: string(tasktier.SourceUnavailable), Problem: "the tier set could not be resolved now", Tiers: []TaskTierOut{}}
	}
	out := &TaskTiersOut{Source: string(a.Source), Repo: a.Repo, SHA: a.SHA, Version: a.Version, Stale: a.Stale, Problem: a.Problem, Gates: a.Gates, Tiers: []TaskTierOut{}}
	if a.Source != tasktier.SourceRepo && a.Source != tasktier.SourceUnavailable {
		out.Repo, out.SHA = "", ""
	}
	if a.Reading {
		out.Problem = "the repo's tier file is being read for the first time: ask again in a minute"
	}
	for _, is := range a.Issues {
		out.Issues = append(out.Issues, is.String())
	}
	out.Tiers = tiersOut(a.Set)
	return out
}

func tiersOut(set tasktier.Set) []TaskTierOut {
	out := make([]TaskTierOut, 0, len(set))
	for i := range set {
		t := &set[i]
		out = append(out, TaskTierOut{Name: t.Name, Describe: t.Describe, Paths: t.Paths, WholeDiff: t.WholeDiff, Split: t.Split, Automerge: t.Automerge, PersonCheck: t.PersonCheck, Unmatched: t.Unmatched, NoArchitect: t.NoArchitect, Tests: t.Tests, TestsCover: t.TestsCover, Reactions: t.Reactions, Checks: t.Checks})
	}
	return out
}
