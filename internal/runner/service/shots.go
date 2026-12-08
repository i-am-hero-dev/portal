package service

import (
	"bytes"
	"context"
	"regexp"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner"
	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/errx"
)

// shotNameRe: the names browsercheck gives its screenshots ("today-390-dark.png").
var shotNameRe = regexp.MustCompile(`^[A-Za-z0-9_-]{1,80}-[0-9]{2,5}-(light|dark)\.png$`)

// pngMagic opens every PNG file.
var pngMagic = []byte("\x89PNG\r\n\x1a\n")

// AttachShot attaches one screenshot of the browser check (HERO-303) of the
// runner's own live auto run to its task, as "browser-<name>". Unlike
// AttachFile it takes runs with repos (the check runs on a repo's app) but
// only PNG files with browsercheck's names, at most MaxRunShots per run.
func (s *Runs) AttachShot(ctx context.Context, rn *model.Runner, runID, name string, data []byte) error {
	if s.attacher == nil {
		return errx.Forbidden("attachments are not enabled on this hub")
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
	if !shotNameRe.MatchString(name) || !bytes.HasPrefix(data, pngMagic) {
		return errx.Validation("a screenshot is a PNG named <page>-<width>-<light|dark>.png")
	}
	stored := "browser-" + name
	ok, err := s.cfg.Runs.PushCapped(ctx, rn.TenantID, id, "shots", stored, proto.MaxRunShots)
	if err != nil {
		return err
	}
	if !ok {
		return errx.Validation("more than 12 screenshots on this run")
	}
	got, err := s.attacher.Add(ctx, r.TaskID, stored, data)
	if err != nil {
		if perr := s.cfg.Runs.Pull(ctx, rn.TenantID, id, "shots", stored); perr != nil {
			return perr
		}
		return err
	}
	if got != "" && got != stored {
		if rerr := s.cfg.Runs.ReplaceInList(ctx, rn.TenantID, id, "shots", stored, got); rerr != nil {
			return rerr
		}
	}
	s.changed(r)
	return nil
}
