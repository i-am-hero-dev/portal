//go:build integration

package storage_test

import (
	"os"
	"testing"

	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/dockertool/dockermongo"
)

// The tests share one database of one MongoDB, each with owners of its own.
func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// newOwner is a tenant that no other test of the package has.
func newOwner(name string) string { return name + "-" + bson.NewObjectID().Hex() }
