// Package delivery tracks where a task's work is on its way to users
// (HERO-95/99): branch, pull request, merged, deployed.
package delivery

import (
	"context"
	"errors"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/errx"
)

// ErrNotFound: the task has no delivery record yet (nothing seen on GitHub).
var ErrNotFound = errx.NotFound("no delivery record")

// Errors of a hold on a pull request.
var (
	ErrNoOpenPR     = errx.NotFound("iamhero knows no open pull request with this number in the project")
	ErrOnHold       = errx.Conflict("this pull request is on hold already")
	ErrMerging      = errx.Conflict("this pull request is being merged at this moment. If it goes through, hold its commit on the default branch instead (hold_commit with sha)")
	ErrNoHold       = errx.NotFound("this hold is not in force any more")
	ErrHeldByPerson = errx.Forbidden("a person set this hold, so an orchestrator run cannot end it. The owner clears it on the task page of the pull request")
)

// ErrStale: somebody else saved the record after it was read.
var ErrStale = errx.Conflict("the delivery record was changed meanwhile")

// Storage keeps one delivery record per task.
type Storage interface {
	// Find returns the task's record, or ErrNotFound.
	Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
	// Save writes the whole record (insert or replace) for its task, or returns
	// ErrStale when it was saved since d was read. Use Change, which tries again.
	Save(ctx context.Context, d *model.Delivery) error
	// ByTasks returns the records of the given tasks in ONE query; tasks
	// without a record are simply absent. For list pages (HERO-101).
	ByTasks(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error)
	// OpenPRsOf returns the records of the given tasks that have an open pull
	// request, with their branches and pull requests only, in one query.
	OpenPRsOf(ctx context.Context, taskIDs []bson.ObjectID) ([]model.Delivery, error)
	// WithCommits returns the tenant's records that hold any of the full
	// commit shas (at most MaxDeployCommits are asked at once).
	WithCommits(ctx context.Context, shas []string) ([]model.Delivery, error)
	// WithHead returns the tenant's records that hold the full commit sha, as a
	// commit or as the head of a pull request.
	WithHead(ctx context.Context, sha string) ([]model.Delivery, error)
	// WithMerge returns the tenant's records that have a pull request merged as the full
	// commit sha.
	WithMerge(ctx context.Context, sha string) ([]model.Delivery, error)
	// Holding returns the tenant's records that have the full commit sha anywhere: as a
	// commit, or on a pull request or a branch, now or before.
	Holding(ctx context.Context, sha string) ([]model.Delivery, error)
	// HoldingAny returns the tenant's records that have any of the full commit shas as a
	// commit, as a pull request head or under one.
	HoldingAny(ctx context.Context, shas []string) ([]model.Delivery, error)
	// WithPR returns the project's records that have the pull request number, of any repo.
	WithPR(ctx context.Context, projectID bson.ObjectID, number int) ([]model.Delivery, error)
	// WithHold returns the project's records whose pull request has the hold.
	WithHold(ctx context.Context, projectID, holdID bson.ObjectID) ([]model.Delivery, error)
	// Undeployed returns the project's merged records with no deploy to env.
	Undeployed(ctx context.Context, projectID bson.ObjectID, env string) ([]model.Delivery, error)
	DeployedRepos
}

// MaxDeployCommits bounds one deploy marker: a release older than that many
// commits is marked by its newest ones only.
const MaxDeployCommits = 500

// Deploy is a deploy marker: the commits that went live in env.
type Deploy struct {
	Env     string
	SHA     string   // the released head
	Commits []string // full shas released since the previous deploy
}

// Rollback says that env went back to an older release.
type Rollback struct {
	Env     string
	Commits []string // full shas that env had and has no more
}

// DeployResult says which tasks the release marked.
type DeployResult struct {
	Tasks []string `json:"tasks"`
	// RolledBack are the tasks that are not deployed any more; absent when the
	// marker was not about a rollback.
	RolledBack []string `json:"rolled_back,omitzero"`
	// Unchecked are tasks whose production checks could not be started now that
	// all their merges are live. The marker counts all the same.
	Unchecked []string `json:"checks_not_started,omitempty"`
}

// CIRecorder is the task side of check runs: it keeps the run as the result
// of the task's matching @ci scenarios (HERO-144). ctx carries the tenant.
// It is optional: a deployment without it ignores check runs.
type CIRecorder interface {
	RecordCheckRun(ctx context.Context, taskID bson.ObjectID, run CheckRun) error
}

// CheckLog keeps how the checks of a project's default branch ended. ctx carries
// the tenant; the run is of an app whose word counts. It is optional.
type CheckLog interface {
	CheckFinished(ctx context.Context, projectID bson.ObjectID, run *CheckRun) error
}

// MergedCommits has the commits of a merged pull request read from GitHub and
// recorded, in the background. ctx carries the tenant. It is optional: without
// it only what the pushes tell is known.
type MergedCommits interface {
	Read(ctx context.Context, taskID bson.ObjectID, repo string, number int) error
}

// CIResults has the result of the check of the task's pull requests at sha read from
// GitHub and recorded, in the background. ctx carries the tenant. It is optional; an error
// is logged and never fails the webhook: the record says that the read is due (PR.CIDue).
type CIResults interface {
	Read(ctx context.Context, taskID bson.ObjectID, repo, sha string) error
}

// MergeLooks has a task looked at whose pull requests are all merged: it may be
// closed now. It runs in the background and may be asked again for the same merge.
// ctx carries the tenant. It is optional; an error makes GitHub send the event again.
type MergeLooks interface {
	Look(ctx context.Context, taskID bson.ObjectID) error
}

// PRTasks has a pull request and its commits read from GitHub, and the pull request tied
// to every task of the project that a commit of it names as its work (taskkey.OfWork)
// and to no other but that of its branch, in the background. pr names it, and what it
// says beside is used only where GitHub is not asked. ctx carries the tenant. It is
// optional: without it only the task of the branch has the pull request. An error makes
// GitHub send the event again.
type PRTasks interface {
	Read(ctx context.Context, projectID bson.ObjectID, projectKey string, pr *model.PR) error
	// ReadIfNew is Read for an event that says nothing new of the commits: it asks for
	// nothing when the head and base of pr are read already or are being read.
	ReadIfNew(ctx context.Context, projectID bson.ObjectID, projectKey string, pr *model.PR) error
}

// AutoMergeTrigger starts the auto-merge flow of one PR (HERO-171). It is
// optional: a hub without Temporal or without the setting ignores check runs
// for this purpose. An error is logged by the caller and never fails the
// webhook: the next completed check run of the commit tries again.
type AutoMergeTrigger interface {
	Trigger(ctx context.Context, req AutoMergeRequest) error
	// Again is Trigger for a PR whose wait ended: a flow that is just about to
	// give up looks once more.
	Again(ctx context.Context, req AutoMergeRequest) error
}

// BaseMoves has the approved open pull requests of a project in repo looked at, in the
// background, after a push of sha to the default branch: GitHub sends no event when one
// conflicts now. ctx carries the tenant. It is optional; an error is logged and never
// fails the webhook, a regular look comes later.
type BaseMoves interface {
	BaseMoved(ctx context.Context, projectID bson.ObjectID, repo, sha string) error
}

// LiveHeads has the last commits of the task's own open pull requests in repo read
// from GitHub and recorded, in the background: the events come in any order and can
// be missing. ctx carries the tenant. It is optional; an error is logged and never
// fails the webhook.
type LiveHeads interface {
	Read(ctx context.Context, taskID bson.ObjectID, repo string) error
}

// ErrNoAccess: the GitHub App may not read the repo.
var ErrNoAccess = errors.New("the iamhero GitHub App cannot read this repo")

// PRHeads answers how a pull request is on GitHub now.
type PRHeads interface {
	// Head returns the last commit, the state and the base. The error can be
	// ErrNoAccess.
	Head(ctx context.Context, tenantID, repo string, number int) (model.Live, error)
}

// HeadMoves is told when the last commit of a task's own open pull request
// changed: what was read of the one before says nothing about it. ctx carries the
// tenant, prs are the numbers of those in repo. It can be told of the same commit again.
type HeadMoves interface {
	HeadMoved(ctx context.Context, taskID bson.ObjectID, repo string, prs []int) error
}

// PushedWork is told of work that may answer a review that sent the task back, so
// that it gets its review without a hand-over. ctx carries the tenant. It is
// optional; an error is logged and never fails the webhook.
type PushedWork interface {
	Pushed(ctx context.Context, taskID bson.ObjectID, w PushedWorkOf) error
}

// PushedWorkOf is what was pushed to Repo: new commits of the task on the default
// branch, or a new last commit of its own open pull request PR.
type PushedWorkOf struct {
	Repo string
	SHAs []string
	PR   int
	// At is when it was pushed; zero: now.
	At time.Time
}

// LabelLooks has the labels of a task's pull requests looked at again.
type LabelLooks interface {
	Look(ctx context.Context, tenantID string, taskID bson.ObjectID) error
}
