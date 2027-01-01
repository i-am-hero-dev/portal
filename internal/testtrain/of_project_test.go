package testtrain_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/testtrain"
	"iamhero.dev/internal/testtrain/mocks"
)

func TestOfProject(t *testing.T) {
	down := errors.New("down")
	for name, c := range map[string]struct {
		kinds []testtrain.Kind
		repos error
		named bool
	}{
		"a repo that names tests": {kinds: []testtrain.Kind{{Name: "unit"}}, named: true},
		"no tests configured":     {},
		"the repos are unread":    {repos: down},
	} {
		t.Run(name, func(t *testing.T) {
			source := mocks.NewSource(t)
			if c.repos == nil {
				source.EXPECT().Kinds(mock.Anything, "alice", "acme/shop").Return(c.kinds, nil).Once()
			}
			repos := func(context.Context, bson.ObjectID) ([]string, error) { return []string{"acme/shop"}, c.repos }

			named, err := testtrain.OfProject(source, repos)(t.Context(), "alice", bson.NewObjectID())

			assert.ErrorIs(t, err, c.repos)
			assert.Equal(t, c.named, named)
		})
	}
}

func TestOfProject_NobodyPlansTests(t *testing.T) {
	named, err := testtrain.OfProject(nil, nil)(t.Context(), "alice", bson.NewObjectID())

	assert.NoError(t, err)
	assert.False(t, named)
}
