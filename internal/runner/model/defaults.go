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
	// RunnerID is the default machine; nil = any machine.
	RunnerID *bson.ObjectID `bson:"runnerID,omitempty"`
	// DefaultRepo is one of the project's repos (owner/name, lowercase,
	// HERO-183): an agent run of a task that names no repo: tag works in it
	// instead of a scratch folder. "" = off, scratch as before.
	DefaultRepo string `bson:"defaultRepo,omitempty"`
	// AutoMerge: the GitHub App squash-merges a PR of an agent run of this
	// project once every check on its head passed (HERO-171). Off by default
	// and never implied by another setting.
	AutoMerge bool `bson:"autoMerge,omitempty"`
	// RequiredChecks are the check names auto-merge requires on a PR head:
	// every one must be present and successful (HERO-263). Empty = only
	// "every check that ran passed".
	RequiredChecks []string `bson:"requiredChecks,omitempty"`
	// Pipeline is the pipeline an agent run of this project uses when the
	// task carries no pipeline: tag (name@vN, e.g. review@v1). "" = the
	// built-in DefaultPipeline. Only the owner sets it, like the tag.
	Pipeline string `bson:"pipeline,omitempty"`
}
