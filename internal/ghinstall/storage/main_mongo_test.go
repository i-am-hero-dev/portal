//go:build integration

package storage_test

import (
	"os"
	"testing"

	"iamhero.dev/pkg/dockertool/dockermongo"
)

// The tests share one MongoDB, each in a database of its own.
func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }
