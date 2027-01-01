//go:build integration

package storage_test

import (
	"os"
	"testing"

	"iamhero.dev/pkg/dockertool/dockermongo"
)

// TestMain removes the shared Mongo container the suites started.
func TestMain(m *testing.M) {
	code := m.Run()
	dockermongo.StopShared()
	os.Exit(code)
}
