//go:build integration

// Package storage_test checks on a real MongoDB what package page keeps there,
// through its exported API.
package storage_test

import (
	"os"
	"testing"

	"iamhero.dev/pkg/dockertool/dockermongo"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }
