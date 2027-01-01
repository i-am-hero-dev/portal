//go:build integration

package storage_test

import (
	"context"

	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/errx"
)

// FindByID is reached from Temporal activities (the task service reads a
// task's project): without a tenant it returns an error, not a panic.
func (s *ProjectStorageSuite) TestFindByID_NoTenantIsRefused() {
	base := tenantCtx("tenant-bare")
	p := &model.Project{TenantID: "tenant-bare", Name: "Bare", Key: "BARE"}
	s.Require().NoError(s.storage.Create(base, p))

	s.NotPanics(func() {
		_, err := s.storage.FindByID(context.Background(), p.ID)
		s.Require().Error(err)
		s.Equal(401, errx.HTTPStatus(err))
	})
	got, err := s.storage.FindByID(base, p.ID)
	s.Require().NoError(err)
	s.Equal(p.ID, got.ID)
}

// The count of the pace lists the projects of its tenant in an activity.
func (s *ProjectStorageSuite) TestBriefByTenant_NoTenantIsRefused() {
	base := tenantCtx("tenant-brief")
	s.Require().NoError(s.storage.Create(base, &model.Project{TenantID: "tenant-brief", Name: "Brief", Key: "BRIEF"}))
	s.NotPanics(func() {
		got, err := s.storage.BriefByTenant(context.Background())
		s.Require().Error(err)
		s.Nil(got)
		s.Equal(401, errx.HTTPStatus(err))
	})
	got, err := s.storage.BriefByTenant(base)
	s.Require().NoError(err)
	s.Len(got, 1)
}
