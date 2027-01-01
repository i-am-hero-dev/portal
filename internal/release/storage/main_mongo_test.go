//go:build integration

package storage

import (
	"os"
	"testing"

	"iamhero.dev/pkg/dockertool/dockermongo"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }
