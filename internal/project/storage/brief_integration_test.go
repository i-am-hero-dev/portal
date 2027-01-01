//go:build integration

package storage_test

import (
	"iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/filltest"
)

// The session pages and the folder rules read projects without their long texts.
func (s *ProjectStorageSuite) TestBrief_LeavesOutTheLongTexts() {
	ctx := tenantCtx("tenant-brief-texts")
	p := &model.Project{TenantID: "tenant-brief-texts", Name: "Demo", Key: "BTX", Description: "d", PRD: "a long text", PRDDraft: &model.PRDDraft{Text: "a draft"}, Overview: "another one"}
	s.Require().NoError(s.storage.Create(ctx, p))

	one, err := s.storage.BriefByID(ctx, p.ID)
	s.Require().NoError(err)
	all, err := s.storage.BriefByTenant(ctx)
	s.Require().NoError(err)
	s.Require().Len(all, 1)
	for _, got := range append(all, one) {
		s.Equal("BTX", got.Key)
		s.Equal("Demo", got.Name)
		s.Empty(got.Description + got.PRD + got.Overview)
		s.Nil(got.PRDDraft)
	}
}

// What a brief read gives is a list of fields: each of them comes back.
func (s *ProjectStorageSuite) TestBrief_RoundTripOfEveryReadField() {
	ctx := tenantCtx("tenant-brief-fields")
	want := &model.Project{}
	filltest.Fill(want)
	want.TenantID = "tenant-brief-fields"
	_, err := s.ses.Collection("projects").InsertOne(ctx, want)
	s.Require().NoError(err)

	got, err := s.storage.BriefByID(ctx, want.ID)
	s.Require().NoError(err)
	for _, field := range []string{"key", "name", "area", "settings", "deletedAt"} {
		s.Equal(filltest.Field(s.T(), want, field), filltest.Field(s.T(), got, field), field)
	}
}

// An area limit compares areas without case.
func (s *ProjectStorageSuite) TestAreaScope_IgnoresCase() {
	ctx := tenantCtx("tenant-area-case")
	p := &model.Project{TenantID: "tenant-area-case", Name: "Work", Key: "CASE", Area: "WORK"}
	s.Require().NoError(s.storage.Create(ctx, p))
	got, err := s.storage.FindByTenant(areascope.With(ctx, &areascope.Scope{Areas: []string{"work"}}))
	s.Require().NoError(err)
	s.Require().Len(got, 1)
	s.Equal(p.ID, got[0].ID)
}
