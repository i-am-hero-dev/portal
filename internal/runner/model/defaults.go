package model

import "go.mongodb.org/mongo-driver/v2/bson"

// RunDefault is a project's default for agent runs (HERO-196): the mode the
// task page offers first and the machine it preselects. One per project.
type RunDefault struct {
	TenantID   string        `bson:"tenantID"`
	ProjectID  bson.ObjectID `bson:"projectID"`
	ProjectKey string        `bson:"projectKey"`
	// Mode is test, auto or hands-on; "" = no default mode.
	Mode string `bson:"mode,omitempty"`
	// RunnerID is the default machine of the person whose tenant it is; nil =
	// any machine. The service puts the caller's own machine here on reading.
	RunnerID *bson.ObjectID `bson:"runnerID,omitempty"`
	// Members are the own parts (OwnDefaults) of the other members of a shared
	// tenant, by person: a run goes only to a machine of who starts it, and
	// nobody else decides what it may do there.
	Members map[string]OwnDefaults `bson:"members,omitempty"`
	// DefaultRepo is one of the project's repos (owner/name, lowercase,
	// HERO-183): an agent run of a task that names no repo: tag works in it
	// instead of a scratch folder. "" = off, scratch as before.
	DefaultRepo string `bson:"defaultRepo,omitempty"`
	// AutoMerge: the GitHub App squash-merges a PR of an agent run of this
	// project once every check on its head passed and a review said ok to
	// it. Off by default and never implied by another setting.
	AutoMerge bool `bson:"autoMerge,omitempty"`
	// ReviewEvery: every hand-over of a task of this project is reviewed by
	// another model (Codex for the work of Claude, where a machine hosts it), and merging and closing wait for its ok. Off by default.
	ReviewEvery bool `bson:"reviewEvery,omitempty"`
	// RequiredChecks are the check names auto-merge requires on a PR head:
	// every one must be present and successful (HERO-263). Empty = only
	// "every check that ran passed".
	RequiredChecks []string `bson:"requiredChecks,omitempty"`
	// Pipeline is the pipeline an agent run of this project uses when the
	// task carries no pipeline: tag (name@vN, e.g. review@v1). "" = the
	// built-in DefaultPipeline. Only the owner sets it, like the tag.
	Pipeline string `bson:"pipeline,omitempty"`
	// ApprovalRules settle a hosted session's routine tool requests before
	// they reach a person: "allow Bash(git status*)", first match wins.
	ApprovalRules []string `bson:"approvalRules,omitempty"`
	// GoalRules are the owner's rules for hosted sessions. They go into the
	// session's goal as rules, apart from the task's own text.
	GoalRules string `bson:"goalRules,omitempty"`
	// Danger: agent runs of this project start with every tool call allowed.
	// Off by default; only a signed-in person turns it on.
	Danger bool `bson:"danger,omitempty"`
	// LendRepos are the project's repos (owner/name, lowercase) where the other
	// members' agent runs and auto-merge may act through this person's GitHub
	// connection. By name, because any member can add a repo to the project.
	LendRepos []string `bson:"lendRepos,omitempty"`
	// Rev changes with every write, see DefaultStorage.
	Rev bson.ObjectID `bson:"rev,omitempty"`
}
