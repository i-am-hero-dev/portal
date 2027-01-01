package runnercli

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/mock"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/internal/runnercli/mocks"
)

// templatesHub answers with list as it is at the call, or with err.
func templatesHub(t *testing.T, list []proto.VerifyTemplate, err error) *mocks.TemplateFetcher {
	t.Helper()
	hub := mocks.NewTemplateFetcher(t)
	hub.EXPECT().VerifyTemplates(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, string) (*proto.VerifyTemplates, error) {
		if err != nil {
			return nil, err
		}
		return &proto.VerifyTemplates{Templates: list}, nil
	}).Maybe()
	return hub
}

// S9 of HERO-285: a new version on the hub is used by the next run without
// a runner update; with the hub down the cached copy is used and said so.
func TestLoadTemplates_HubThenCacheThenBuiltin(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "tpl.json")
	ctx := context.Background()

	set, warn := loadTemplates(ctx, templatesHub(t, nil, errors.New("down")), "HERO", cache)
	assert.Equal(t, "built-in", set.Origin)
	assert.Contains(t, warn, "no cache")

	list := []proto.VerifyTemplate{{Name: "go", Version: 2, Image: "img:2", Commands: []string{"make check"}, Own: true}}
	hub := templatesHub(t, list, nil)
	set, warn = loadTemplates(ctx, hub, "HERO", cache)
	require.Empty(t, warn)
	assert.Equal(t, "hub", set.Origin)
	p, err := planVerify(nil, dirWith(t, "go.mod"), set)
	require.NoError(t, err)
	assert.Equal(t, "template go@v2 (go.mod, yours)", p.Label())
	assert.Equal(t, []string{"make check"}, p.Commands)
	assert.Equal(t, "img:2", p.Image)

	list[0].Version = 3
	set, _ = loadTemplates(ctx, hub, "HERO", cache)
	tpl, _ := set.find("go")
	assert.Equal(t, 3, tpl.Version, "the fresh version, no runner update")

	set, warn = loadTemplates(ctx, templatesHub(t, nil, errors.New("down")), "HERO", cache)
	assert.Equal(t, "cache", set.Origin)
	assert.Contains(t, warn, "from the cache")
	tpl, _ = set.find("go")
	assert.Equal(t, 3, tpl.Version)
}

func TestMergeVerifyTemplates(t *testing.T) {
	got := proto.MergeVerifyTemplates([]proto.VerifyTemplate{{Name: "go", Version: 4, Image: "x"}, {Name: "jira-sync", Version: 1, Image: "y"}})
	names := map[string]proto.VerifyTemplate{}
	for _, g := range got {
		names[g.Name] = g
	}
	assert.True(t, names["go"].Own)
	assert.Equal(t, 4, names["go"].Version)
	assert.False(t, names["node"].Own)
	assert.True(t, names["jira-sync"].Own)
}
