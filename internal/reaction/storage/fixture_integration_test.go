//go:build integration

package storage_test

import (
	"os"
	"strings"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/reaction"
	"iamhero.dev/pkg/dockertool/dockermongo"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// StoreSuite works in the database of the package, each test a tenant of its own.
type StoreSuite struct {
	suite.Suite
	store *reaction.Store
}

func TestStoreSuite(t *testing.T) { suite.Run(t, new(StoreSuite)) }

func (s *StoreSuite) SetupTest() {
	s.store = reaction.NewStore(dockermongo.PackageDatabase(s.T()))
	s.Require().NoError(s.store.EnsureIndexes(s.T().Context()))
}

var first = strings.Repeat("a1", 20)

func request(task bson.ObjectID, sha, review, holds string) *reaction.Record {
	return &reaction.Record{TaskID: task, TaskKey: "DEMO-1", Repo: "acme/shop", SHA: sha, Review: review, Holds: holds, State: reaction.StateRequested}
}
