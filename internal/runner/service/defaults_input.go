package service

import "iamhero.dev/internal/runner/model"

// DefaultsInput is the run defaults form of one project.
type DefaultsInput struct {
	ProjectKey string
	// Mode, RunnerID and Repo: "" = no default for that part. Repo is
	// owner/name of one of the project's repos.
	Mode, RunnerID, Repo string
	// AutoMerge turns on auto-merge of the project's agent PRs.
	// RequiredChecks are the check names it needs, comma separated.
	AutoMerge      bool
	RequiredChecks string
	// ReviewEvery has every hand-over reviewed by another model.
	ReviewEvery bool
	// Pipeline is the default pipeline of agent runs, "" = built in.
	Pipeline string
	// ApprovalRules has one approval rule of hosted sessions per line.
	ApprovalRules string
	// GoalRules are the owner's rules for hosted sessions, free text.
	GoalRules string
	// Danger is DangerOn, or anything else for off.
	Danger model.DangerChoice
	// LendRepos are the repos where the other members may use the caller's
	// GitHub connection.
	LendRepos []string
}
