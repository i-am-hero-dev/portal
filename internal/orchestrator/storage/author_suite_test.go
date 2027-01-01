//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/suite"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
	"iamhero.dev/pkg/tenant"
)

// AuthorSuite is what a run is told of the sessions that wrote a commit or read a message.
// Its cases work in the database of the package, each with a tenant of its own.
type AuthorSuite struct {
	suite.Suite
	ses *mg.Session
}

func TestAuthorSuite(t *testing.T) { suite.Run(t, new(AuthorSuite)) }

func (s *AuthorSuite) SetupTest() { s.ses = dockermongo.PackageDatabase(s.T()) }

// tenant is a new one, with its context.
func (s *AuthorSuite) tenant() (string, context.Context) {
	tid := "tenant-" + bson.NewObjectID().Hex()
	return tid, tenant.Set(context.Background(), tid)
}
