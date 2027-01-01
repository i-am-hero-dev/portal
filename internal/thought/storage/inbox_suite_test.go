//go:build integration

package storage_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.uber.org/zap"

	"iamhero.dev/internal/thought/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// InboxSuite works in the database of the package, each test a tenant of its own.
type InboxSuite struct {
	suite.Suite
	ses   *mg.Session
	store *storage.MongoStorage
}

func TestInboxSuite(t *testing.T) { suite.Run(t, new(InboxSuite)) }

func (s *InboxSuite) SetupTest() {
	s.ses = dockermongo.PackageDatabase(s.T())
	s.store = storage.NewMongoStorage(s.ses, zap.NewNop())
	s.Require().NoError(s.store.EnsureIndexes(s.T().Context()))
}
