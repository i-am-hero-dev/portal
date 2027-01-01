//go:build integration

package storage_test

import (
	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
)

// An area-limited token lists, reads and changes only projects in its
// areas; projects without an area are outside every scope.
func (s *ProjectStorageSuite) TestAreaScope_LimitsProjects() {
	base := tenantCtx("tenant-area")
	work := &model.Project{TenantID: "tenant-area", Name: "Acme", Key: "ACME", Area: "Work"}
	home := &model.Project{TenantID: "tenant-area", Name: "Pump", Key: "PUMP", Area: "Home"}
	none := &model.Project{TenantID: "tenant-area", Name: "Loose", Key: "LOOSE"}
	for _, p := range []*model.Project{work, home, none} {
		s.Require().NoError(s.storage.Create(base, p))
	}

	ctx := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}})

	list, err := s.storage.FindByTenant(ctx)
	s.Require().NoError(err)
	s.Require().Len(list, 1)
	s.Equal("ACME", list[0].Key)

	_, err = s.storage.FindByID(ctx, home.ID)
	s.Error(err)
	_, err = s.storage.FindByID(ctx, none.ID)
	s.Error(err)

	before := *home
	home.Name = "renamed by a work agent"
	s.ErrorIs(s.storage.Update(ctx, &before, home), project.ErrProjectNotFound)
	s.Error(s.storage.SoftDelete(ctx, home.ID))

	all, err := s.storage.FindByTenant(base)
	s.Require().NoError(err)
	s.Len(all, 3, "unlimited request sees every project")

	n, err := s.storage.CountByTenant(ctx)
	s.Require().NoError(err)
	s.EqualValues(3, n, "billing count is not area-scoped")
}

// The scope compares names case-insensitively and by the whole name: a
// token limited to "Work" sees a project stored as "work", never "Workshop".
func (s *ProjectStorageSuite) TestAreaScope_IgnoresCaseButMatchesWholeName() {
	base := tenantCtx("tenant-case")
	for _, p := range []*model.Project{
		{TenantID: "tenant-case", Name: "Lower", Key: "LOW", Area: "work"},
		{TenantID: "tenant-case", Name: "Upper", Key: "UP", Area: "WORK"},
		{TenantID: "tenant-case", Name: "Shop", Key: "SHOP", Area: "Workshop"},
		{TenantID: "tenant-case", Name: "Regex", Key: "RGX", Area: "Wo.k"},
	} {
		s.Require().NoError(s.storage.Create(base, p))
	}

	ctx := areascope.With(base, &areascope.Scope{Areas: []string{"Work"}})
	list, err := s.storage.FindByTenant(ctx)
	s.Require().NoError(err)
	keys := make([]string, 0, len(list))
	for _, p := range list {
		keys = append(keys, p.Key)
	}
	s.ElementsMatch([]string{"LOW", "UP"}, keys)
}
