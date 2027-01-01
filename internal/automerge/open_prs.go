package automerge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
	"iamhero.dev/pkg/tenant"
)

// OpenPRs judges open pull requests again when something other than a check
// changed: a verdict was given, or the project turned auto-merge on. ctx carries
// the tenant.
type OpenPRs struct {
	Records interface {
		Find(ctx context.Context, taskID bson.ObjectID) (*model.Delivery, error)
		WithOpenPRs(ctx context.Context, projectID bson.ObjectID) ([]model.Delivery, error)
	}
	Start Again
	// Merged looks at a task whose pull requests are all merged; nil = nobody does.
	Merged delivery.MergeLooks
}

// Task judges the open pull requests of a task. When all are merged the verdict came after
// the merge, and it is looked at whether the task can be closed.
func (o *OpenPRs) Task(ctx context.Context, taskID bson.ObjectID) error {
	rec, err := o.Records.Find(ctx, taskID)
	if errors.Is(err, delivery.ErrNotFound) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("load the delivery record: %w", err)
	}
	if _, all := rec.AllMerged(); all && o.Merged != nil {
		return o.Merged.Look(ctx, taskID)
	}
	return o.judge(ctx, rec)
}

// Project judges all open pull requests of a project. One that cannot be started
// does not stop the others.
func (o *OpenPRs) Project(ctx context.Context, projectID bson.ObjectID) error {
	recs, err := o.Records.WithOpenPRs(ctx, projectID)
	if err != nil {
		return err
	}
	var failed []error
	for i := range recs {
		failed = append(failed, o.judge(ctx, &recs[i]))
	}
	return errors.Join(failed...)
}

func (o *OpenPRs) judge(ctx context.Context, rec *model.Delivery) error {
	var failed []error
	for _, req := range requests(ctx, rec) {
		if err := o.Start.Again(ctx, req); err != nil {
			failed = append(failed, fmt.Errorf("judge PR #%d of %s again: %w", req.PR, rec.TaskKey, err))
		}
	}
	return errors.Join(failed...)
}

// requests are the heads of the open pull requests of the record.
func requests(ctx context.Context, rec *model.Delivery) []delivery.AutoMergeRequest {
	var out []delivery.AutoMergeRequest
	for _, pr := range rec.OwnPRs() {
		out = append(out, delivery.AutoMergeRequest{
			TenantID: tenant.Get(ctx), ProjectID: rec.ProjectID, TaskID: rec.TaskID, TaskKey: rec.TaskKey,
			Repo: strings.ToLower(pr.Repo), PR: pr.Number, SHA: pr.HeadSHA,
		})
	}
	return out
}
