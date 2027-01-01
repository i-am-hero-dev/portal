package runnercli

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/gitsha"
	"iamhero.dev/pkg/utc"
)

// resolutionHub is the part of the hub that has resolution jobs.
type resolutionHub interface {
	// LeaseResolution returns the next job, nil when none came within the wait.
	LeaseResolution(ctx context.Context) (*proto.ResolutionJob, error)
	ReportResolution(ctx context.Context, id string, r *proto.ResolutionReport) error
}

var _ resolutionHub = (*Client)(nil)

// LeaseResolution implements resolutionHub.
func (c *Client) LeaseResolution(ctx context.Context) (*proto.ResolutionJob, error) {
	var out proto.ResolutionJob
	ok, err := c.postMaybe(ctx, proto.PathResolutionLease, struct{}{}, &out)
	if err != nil || !ok {
		return nil, err
	}
	return &out, nil
}

// ReportResolution implements resolutionHub.
func (c *Client) ReportResolution(ctx context.Context, id string, r *proto.ResolutionReport) error {
	var none struct{}
	err := c.post(ctx, fmt.Sprintf(proto.PathResolutionReportFmt, id), r, &none)
	if errors.Is(err, errNoContent) {
		return nil
	}
	return err
}

// resolutions makes merge patches until ctx ends, one at a time. It runs no code of the
// repo, so every machine does it, beside its agents and tests.
func (l *Loop) resolutions(ctx context.Context) {
	hub, ok := l.Hub.(resolutionHub)
	if !ok {
		return
	}
	for ctx.Err() == nil {
		if l.resolutionsFull() || l.restartDue() {
			sleepCtx(ctx, min(l.Beat, 5*time.Second))
			continue
		}
		// A hub that answers at once is not asked in a tight loop.
		pause := min(l.Beat, 5*time.Second)
		since := utc.Now()
		j, err := hub.LeaseResolution(ctx)
		var he *HubError
		switch {
		case errors.Is(err, ErrRevoked):
			return // Leases ends the runner
		case errors.As(err, &he) && he.Status == http.StatusNotFound: // a hub older than this runner
			sleepCtx(ctx, 5*time.Minute)
		case err != nil:
			if ctx.Err() == nil {
				l.Log.Warn("ask for a resolution job", zap.Error(err))
				sleepCtx(ctx, pause-utc.Now().Sub(since))
			}
		case j == nil:
			sleepCtx(ctx, pause-utc.Now().Sub(since))
		default:
			l.reportResolved(ctx, hub, j.ID, l.resolve(ctx, j))
		}
	}
}

// resolutionsFull reports too little room for a job: the data folder holds the mirrors, the
// system's temp folder the clone, and they can be on different disks.
func (l *Loop) resolutionsFull() bool {
	return slices.ContainsFunc([]string{l.Cfg.DataDir, os.TempDir()}, func(dir string) bool {
		free, err := l.Doctor.FreeGB(dir)
		return err == nil && free < float64(l.Cfg.MinFreeGB)
	})
}

// reportTries is how often a result is sent when the hub does not answer.
const reportTries = 5

// reportResolved sends the result until the hub has it or refuses it.
func (l *Loop) reportResolved(ctx context.Context, hub resolutionHub, id string, rep *proto.ResolutionReport) {
	for try := 1; ; try++ {
		err := hub.ReportResolution(ctx, id, rep)
		if err == nil {
			return
		}
		var he *HubError
		gone := errors.As(err, &he) && (he.Status == http.StatusNotFound || he.Status == http.StatusBadRequest)
		if gone || try == reportTries || ctx.Err() != nil {
			l.Log.Warn("report a resolution job", zap.String("job", id), zap.Error(err))
			return
		}
		sleepCtx(ctx, min(l.Beat, 5*time.Second))
	}
}

// resolve clones the merge commit and shows how it resolved its conflicts.
func (l *Loop) resolve(ctx context.Context, j *proto.ResolutionJob) *proto.ResolutionReport {
	rep := &proto.ResolutionReport{Lease: j.Lease, Outcome: proto.ResolutionUnavailable}
	patch, err := l.remergePatch(ctx, j)
	switch {
	case errors.Is(err, errOutputTooLarge):
		rep.Outcome = proto.ResolutionTooLong
	case err != nil:
		l.Log.Warn("make a merge patch", zap.String("repo", j.Repo), zap.String("sha", j.SHA), zap.Error(err))
	case strings.TrimSpace(patch) == "":
		rep.Outcome = proto.ResolutionNone
	default:
		rep.Outcome, rep.Patch = proto.ResolutionPatch, patch
	}
	return rep
}

func (l *Loop) remergePatch(ctx context.Context, j *proto.ResolutionJob) (string, error) {
	// Both go into a path or a command.
	if _, err := bson.ObjectIDFromHex(j.ID); err != nil || !gitsha.Full(j.SHA) {
		return "", errors.New("bad resolution job")
	}
	ctx, cancel := context.WithTimeout(ctx, proto.ResolutionTime)
	defer cancel()
	// A new private folder of the system's temp, so it is removed whole. No folder is ever taken
	// for a job's by its name: what a killed runner leaves stays until the system clears its temp.
	job, err := os.MkdirTemp("", "iamhero-resolution-")
	if err != nil {
		return "", err
	}
	defer func() {
		if err := os.RemoveAll(job); err != nil {
			l.Log.Warn("remove a resolution folder", zap.Error(err))
		}
	}()
	dir := filepath.Join(job, "clone")
	if err := l.workspace().cloneAt(ctx, j.ID, j.Repo, j.SHA, dir); err != nil {
		return "", err
	}
	return showRemerge(ctx, dir, j.SHA)
}

// showRemerge is git show --remerge-diff of the merge commit, at most proto.MaxResolution.
func showRemerge(ctx context.Context, dir, sha string) (string, error) {
	out, err := gitBytes(ctx, dir, proto.MaxResolution, "show", "--remerge-diff", "--no-color", "--no-ext-diff", "--no-textconv", "--format=", sha)
	if err != nil {
		return "", err
	}
	return strings.ToValidUTF8(string(out), "?"), nil
}
