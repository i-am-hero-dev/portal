//go:build integration

package storage_test

import "iamhero.dev/internal/project/model"

// A deleted project keeps its key; the keys of another tenant do not count.
func (s *ProjectStorageSuite) TestUsedKeys() {
	ctx := tenantCtx("tenant-keys")
	gone := &model.Project{TenantID: "tenant-keys", Name: "Demo", Key: "DEMO"}
	s.Require().NoError(s.storage.Create(ctx, gone))
	s.Require().NoError(s.storage.SoftDelete(ctx, gone.ID))
	other := tenantCtx("tenant-keys-other")
	s.Require().NoError(s.storage.Create(other, &model.Project{TenantID: "tenant-keys-other", Name: "Demo", Key: "DEMO2"}))

	used, err := s.storage.UsedKeys(ctx, []string{"DEMO", "DEMO2"})
	s.Require().NoError(err)
	s.Equal(map[string]bool{"DEMO": true}, used)
}
