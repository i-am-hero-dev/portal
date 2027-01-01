package service

import (
	"bytes"
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/attachment"
	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/tenant"
)

// RunUploadPublisher restores the grant captured at prepare time. A worker
// must never borrow a newer lease from the current run when retrying a job.
// published is called when the run or its task's files changed, also when a
// result file was refused: the run's line shows the reason.
func RunUploadPublisher(store runner.RunStorage, published func(string, string)) attachment.RunPublisher {
	return func(ctx context.Context, in attachment.RunUpload, taskID bson.ObjectID, name string, data []byte, save func(string) (string, error)) error {
		ctx = proto.WithLeaseEpoch(ctx, in.LeaseEpoch)
		r, err := FileRun(ctx, store, tenant.MustGet(ctx), in.RunnerID, in.RunID, in.Shot)
		if err != nil {
			return err
		}
		if r.TaskID != taskID {
			return runner.ErrRunNotFound
		}
		err = PublishStagedFile(ctx, store, r, name, data, in.Shot, save)
		if why, refused := refusal(err); refused && !in.Shot {
			// The activity may run again: the reason is recorded once.
			if !slices.Contains(r.FilesSkipped, name+": "+why) {
				if _, skipErr := recordSkip(ctx, store, r, name, why); skipErr != nil {
					return skipErr
				}
			}
			published(r.TenantID, r.TaskID.Hex())
			return err
		}
		if err != nil {
			return err
		}
		published(r.TenantID, r.TaskID.Hex())
		return nil
	}
}

// FileRun checks the same live auto-run ownership needed by result files
// and browser screenshots.
func FileRun(ctx context.Context, store runner.RunStorage, tenantID string, runnerID, runID bson.ObjectID, shot bool) (*model.Run, error) {
	r, err := store.Get(ctx, tenantID, runID)
	if err != nil {
		return nil, err
	}
	if err = runner.CheckLease(ctx, r); err != nil {
		return nil, err
	}
	if r.RunnerID == nil || *r.RunnerID != runnerID || !model.IsLive(r.State) || r.Mode != model.ModeAuto {
		return nil, runner.ErrRunNotFound
	}
	if !shot && r.ExitCode != nil && *r.ExitCode != 0 {
		return nil, errx.Conflict("the run did not finish cleanly: its files are not attached")
	}
	return r, nil
}

// CheckStagedFileName applies the runner's file naming rules before issuing
// a write grant and again before publishing the verified object.
func CheckStagedFileName(name string, shot bool) (string, error) {
	if shot {
		if !shotNameRe.MatchString(name) {
			return "", errx.Validation("a screenshot is a PNG named <page>-<width>-<light|dark>.png")
		}
		return "browser-" + name, nil
	}
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || len(name) > 200 {
		return "", errx.Validation("a file needs a name of at most 200 bytes")
	}
	return name, nil
}

// PublishStagedFile reserves the same per-run slot as a legacy upload.
func PublishStagedFile(ctx context.Context, store runner.RunStorage, r *model.Run, name string, data []byte, shot bool, save func(string) (string, error)) error {
	storedName, err := CheckStagedFileName(name, shot)
	if err != nil {
		return err
	}
	field, limit, full := "files", proto.MaxRunFiles, fmt.Sprintf("more than %d files", proto.MaxRunFiles)
	if shot {
		if !bytes.HasPrefix(data, pngMagic) {
			return errx.Validation("a screenshot must be a PNG")
		}
		field, limit, full = "shots", proto.MaxRunShots, fmt.Sprintf("more than %d screenshots on this run", proto.MaxRunShots)
	}
	ok, err := store.PushCapped(ctx, r.TenantID, r.ID, field, storedName, limit)
	if err != nil {
		return err
	}
	if !ok {
		return errx.Validation(full)
	}
	got, err := save(storedName)
	if err != nil {
		if pullErr := store.Pull(ctx, r.TenantID, r.ID, field, storedName); pullErr != nil {
			return pullErr
		}
		return err
	}
	if got != "" && got != storedName {
		return store.ReplaceInList(ctx, r.TenantID, r.ID, field, storedName, got)
	}
	return nil
}
