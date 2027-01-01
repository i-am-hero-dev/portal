//go:build integration

package storage_test

import (
	"os"
	"testing"

	"iamhero.dev/pkg/dockertool/dockermongo"
)

// The tests take turns on one MongoDB.
func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }
