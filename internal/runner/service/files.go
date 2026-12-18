package service

import (
	"context"
	"errors"
	"path/filepath"
	"strings"

	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

// Attacher stores a file on a task (the attachment service; it checks the
// type and the 5 MB limit) and returns the name it stored it under, which is
// cleaned and may differ from the one sent (HERO-223).
type Attacher interface {
	Add(ctx context.Context, taskID bson.ObjectID, name string, data []byte) (storedName string, err error)
}

// SetAttacher enables result files of scratch auto runs (HERO-189).
func (s *Runs) SetAttacher(a Attacher) { s.attacher = a }

// AttachFile attaches one result file of the runner's own auto run (the
// scratch folder, or hero-out/ of a repo run: HERO-311)
// to its task. A refused file (type, size, more than MaxRunFiles) is
// recorded on the run with the reason and returned as a validation error.
func (s *Runs) AttachFile(ctx context.Context, rn *model.Runner, runID, name string, data []byte) error {
	if s.attacher == nil {
		return errx.Forbidden("result files are not enabled on this hub")
	}
	id, err := bson.ObjectIDFromHex(runID)
	if err != nil {
		return runner.ErrRunNotFound
	}
	r, err := s.cfg.Runs.Get(ctx, rn.TenantID, id)
	if err != nil {
		return err
	}
	if r.RunnerID == nil || *r.RunnerID != rn.ID || !model.IsLive(r.State) || r.Mode != model.ModeAuto {
		return runner.ErrRunNotFound
	}
	// An agent that failed leaves no result worth attaching; the runner does
	// not send files then, and the hub does not trust it to hold that rule.
	if r.ExitCode != nil && *r.ExitCode != 0 {
		return errx.Conflict("the run did not finish cleanly: its files are not attached")
	}
	name = filepath.Base(strings.TrimSpace(name))
	if name == "" || name == "." || len(name) > 200 {
		return s.skip(ctx, r, "(no name)", "a file needs a name of at most 200 characters")
	}
	// Take a place among the 10 first, atomically, then attach; a failed
	// attach gives the place back (HERO-189 review: two uploads at once
	// could both pass a length check).
	ok, err := s.cfg.Runs.PushCapped(ctx, rn.TenantID, id, "files", name, proto.MaxRunFiles)
	if err != nil {
		return err
	}
	if !ok {
		return s.skip(ctx, r, name, "more than 10 files")
	}
	stored, err := s.attacher.Add(ctx, r.TaskID, name, data)
	if err != nil {
		if perr := s.cfg.Runs.Pull(ctx, rn.TenantID, id, "files", name); perr != nil {
			return perr
		}
		var de *errx.Error
		if errors.As(err, &de) && de.Kind() != errx.KindInternal {
			return s.skip(ctx, r, name, de.Error())
		}
		return err
	}
	// The run's list shows the name the task really has, not the raw one.
	if stored != "" && stored != name {
		if rerr := s.cfg.Runs.ReplaceInList(ctx, rn.TenantID, id, "files", name, stored); rerr != nil {
			s.cfg.Log.Warn("record the stored name of a result file", zap.String("run", runID), zap.Error(rerr))
		}
	}
	s.changed(r)
	return nil
}

// skip records a refused file on the run and returns the refusal.
// At most maxSkipped refusals are kept (and pushed live): a folder of
// thousands of files must not grow the run document or flood open pages.
func (s *Runs) skip(ctx context.Context, r *model.Run, name, why string) error {
	ok, err := s.cfg.Runs.PushCapped(ctx, r.TenantID, r.ID, "filesSkipped", name+": "+why, maxSkipped)
	if err != nil {
		return err
	}
	if ok {
		s.changed(r)
	}
	return errx.Validation(name + ": " + why)
}

// maxSkipped is how many refused result files a run records.
const maxSkipped = 20
