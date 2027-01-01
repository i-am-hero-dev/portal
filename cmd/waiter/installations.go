package main

import (
	"fmt"

	"go.uber.org/zap"

	"iamhero.dev/internal/ghinstall"
	ghinstallstorage "iamhero.dev/internal/ghinstall/storage"
	runnerstore "iamhero.dev/internal/runner/storage"
	tenantservice "iamhero.dev/internal/tenants/service"
	tenantstorage "iamhero.dev/internal/tenants/storage"
	"iamhero.dev/pkg/mg"
)

// newInstallations builds the rules of who may use a GitHub connection. api is
// needed only to bind a new one, else nil.
func newInstallations(ses *mg.Session, api ghinstall.AppAPI, log *zap.Logger) (*ghinstall.Service, error) {
	members, err := tenantservice.New(tenantstorage.New(ses))
	if err != nil {
		return nil, fmt.Errorf("github installations: tenants: %w", err)
	}
	return ghinstall.New(ghinstallstorage.New(ses), api, runnerstore.NewDefaultStorage(ses), members, log)
}
