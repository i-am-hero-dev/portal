package service

import (
	"context"
	"fmt"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/secscan"
	"iamhero.dev/internal/secscan/model"
	"iamhero.dev/pkg/errx"
	"iamhero.dev/pkg/gitsha"
)

// shown is how many findings the project page lists.
const shown = 50

// Settings is what the pages do with a scan. They are on the session routes only, so a
// token of an agent cannot change the interval.
type Settings struct {
	Store   secscan.Store
	Reads   secscan.Reads
	Changed func(ctx context.Context, projectID bson.ObjectID)
}

// Get returns the scan of a project.
func (s *Settings) Get(ctx context.Context, projectID bson.ObjectID) (*model.Scan, error) {
	return s.Store.Get(ctx, projectID)
}

// Card returns the scan with its newest findings and how many there are.
func (s *Settings) Card(ctx context.Context, projectID bson.ObjectID) (scan *model.Scan, found []model.Finding, total int, err error) {
	if scan, err = s.Store.Get(ctx, projectID); err != nil || scan.Version == 0 {
		return scan, nil, 0, err
	}
	found, total, err = s.Store.Findings(ctx, projectID, shown)
	return scan, found, total, err
}

// SetInterval stores the days between two scans, 0 = off, and whether a model reads too.
// version is the one of the setting that the person saw.
func (s *Settings) SetInterval(ctx context.Context, projectID bson.ObjectID, version, days int, models bool) error {
	if days < 0 || days > model.MaxDays {
		return errx.Validation(fmt.Sprintf("Enter 1 to %d days, or leave it empty to turn the scan off", model.MaxDays))
	}
	if version < 0 {
		return secscan.ErrChanged
	}
	if err := s.Store.SetInterval(ctx, projectID, version, days, models); err != nil {
		return err
	}
	s.Changed(ctx, projectID)
	return nil
}

// Pass lets the scan go on after commits that it could not read; byModel: that no model read.
func (s *Settings) Pass(ctx context.Context, projectID bson.ObjectID, byModel bool, repo, from, to string) error {
	if repo == "" || !gitsha.Full(from) || !gitsha.Full(to) {
		return errx.Validation("bad repo or commit sha")
	}
	pass := s.Store.Pass
	if byModel {
		pass = s.Reads.PassRead
	}
	if err := pass(ctx, projectID, repo, from, to); err != nil {
		return err
	}
	s.Changed(ctx, projectID)
	return nil
}
