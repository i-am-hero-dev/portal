// Package service builds the admin page data from the cross-account storage.
package service

import (
	"context"
	"errors"
	"strings"
	"time"

	"go.uber.org/zap"

	"iamhero.dev/internal/admin"
	"iamhero.dev/internal/admin/model"
	bmodel "iamhero.dev/internal/billing/model"
	"iamhero.dev/pkg/logctx"
	"iamhero.dev/pkg/tenant"
	"iamhero.dev/pkg/utc"
)

// window is how far back the "7d" numbers look.
const window = 7 * 24 * time.Hour

// Service implements admin.Service.
type Service struct {
	store   admin.Storage
	log     *zap.Logger
	usage   admin.UsageReader
	samples admin.TemporalSampleReader
}

var _ admin.Service = (*Service)(nil)

// New requires a storage.
func New(store admin.Storage) (*Service, error) {
	if store == nil {
		return nil, errors.New("admin service: storage is required")
	}
	return &Service{store: store, log: zap.NewNop()}, nil
}

// WithUsage sets the reader of an account's plan usage and a logger for the
// reads that fail; without it the user page shows the counts but no usage.
func (s *Service) WithUsage(u admin.UsageReader, log *zap.Logger) *Service {
	s.usage, s.log = u, log
	return s
}

// WithTemporalSamples sets the storage reader for the System panel.
func (s *Service) WithTemporalSamples(r admin.TemporalSampleReader) *Service {
	s.samples = r
	return s
}

// User reads one account. The plan usage is read as that account (its id is
// its tenant), and a failure only leaves it out: the rest of the page is
// still worth showing.
func (s *Service) User(ctx context.Context, userID string) (*model.UserDetail, error) {
	d, err := s.store.UserDetail(ctx, userID)
	if err != nil {
		return nil, err
	}
	if s.usage != nil {
		u, uerr := s.usage.Usage(tenant.Set(ctx, d.ID))
		if uerr != nil {
			logctx.L(ctx, s.log).Warn("admin user usage failed", zap.String("userID", d.ID), zap.Error(uerr))
		} else {
			d.Usage = u
		}
	}
	return d, nil
}

// Summary counts the installation for the last 7 days.
func (s *Service) Summary(ctx context.Context) (*model.Summary, error) {
	return s.store.Summary(ctx, utc.Now().Add(-window))
}

// Signups groups the sign-ups of the last 30 days. The window is cut on UTC
// days, the same days the panel prints.
func (s *Service) Signups(ctx context.Context) (*model.SignupStats, error) {
	now := utc.Now()
	rows, err := s.store.SignupRows(ctx, model.SignupWindowStart(now))
	if err != nil {
		return nil, err
	}
	st := model.BuildSignupStats(rows, now)
	return &st, nil
}

// Users lists accounts, optionally by a part of the e-mail.
func (s *Service) Users(ctx context.Context, emailPart string) ([]model.User, error) {
	return s.store.ListUsers(ctx, strings.TrimSpace(emailPart), model.MaxUsers)
}

// SetRateTier changes a user's request-rate level; any value other than
// "simple" or "advanced" is a validation error (422).
func (s *Service) SetRateTier(ctx context.Context, userID, tier string) (*model.User, error) {
	t, err := bmodel.ParseRateTier(tier)
	if err != nil {
		return nil, err
	}
	return s.store.SetRateTier(ctx, userID, t)
}

// failureWindow is how far back the System panel counts failures.
const failureWindow = 24 * time.Hour

// System reads the system state. Mongo failures fail the call (the page has
// nothing honest to show); a missing or stale Temporal sample leaves remote health unknown.
func (s *Service) System(ctx context.Context) (*model.System, error) {
	now := utc.Now()
	out := &model.System{Now: now}
	var err error
	if out.Runners, err = s.store.RunnerCounts(ctx, now); err != nil {
		return nil, err
	}
	if out.Errors.FailedRuns, err = s.store.FailedRuns(ctx, now.Add(-failureWindow)); err != nil {
		return nil, err
	}
	if s.samples == nil {
		return out, nil
	}
	sample, err := s.samples.TemporalSample(ctx)
	if err != nil {
		logctx.L(ctx, s.log).Warn("admin system: read Temporal sample", zap.Error(err))
		return out, nil
	}
	out.TemporalSampleAt = sample.At
	out.TemporalStale = sample.Stale(now)
	if !sample.At.IsZero() && !out.TemporalStale {
		out.Waiter = sample.Waiter
		out.Errors.FailedMagicLinkMail = sample.FailedMagicLinkMail
		if sample.FailedWorkflows != nil {
			out.Errors.FailedWorkflows, out.Errors.WorkflowsKnown = *sample.FailedWorkflows, true
		}
	}
	return out, nil
}
