package apps

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.temporal.io/sdk/mocks"
	"go.uber.org/zap"

	"iamhero.dev/internal/apps/config"
	appmocks "iamhero.dev/internal/apps/mocks"
	"iamhero.dev/internal/delivery"
	githubmocks "iamhero.dev/internal/github/mocks"
)

// Only a push to the default branch starts a refresh, after the push is noted;
// a failed note does not keep the refresh from starting.
func TestTierPushSink(t *testing.T) {
	main := delivery.Push{Repo: "acme/app", Ref: "refs/heads/main", DefaultBranch: "main", After: "b2"}
	both := []string{"note acme/app b2", "refresh acme/app"}
	for name, c := range map[string]struct {
		change        func(*delivery.Push)
		inner, noting error
		want          []string
	}{
		"default branch": {want: both},
		"note fails":     {noting: errors.New("mongo"), want: both},
		"other branch":   {change: func(p *delivery.Push) { p.Ref = "refs/heads/x" }},
		"deleted":        {change: func(p *delivery.Push) { p.Deleted = true }},
		"delivery fails": {inner: errors.New("no")},
	} {
		t.Run(name, func(t *testing.T) {
			var calls []string
			notes := appmocks.NewRepoPushNotes(t)
			if len(c.want) > 0 {
				notes.EXPECT().RepoPushed(mock.Anything, "acme/app", "b2").RunAndReturn(func(_ context.Context, repo, sha string) error {
					calls = append(calls, "note "+repo+" "+sha)
					return c.noting
				}).Once()
			}
			s := tierPushSink{Sink: sinkThatAnswers(t, c.inner), tiers: notes, log: zap.NewNop(), refresh: func(_ context.Context, repo string) error {
				calls = append(calls, "refresh "+repo)
				return errors.New("temporal is down") // only logged
			}}
			p := main
			if c.change != nil {
				c.change(&p)
			}
			require.ErrorIs(t, s.Push(context.Background(), &p), c.inner)
			assert.Equal(t, c.want, calls)
		})
	}
}

func TestNewTierPushSink_StartsOnlyWithTheAppKeyAndTemporal(t *testing.T) {
	cfg := &config.Config{}
	assert.Nil(t, newTierPushSink(githubmocks.NewSink(t), nil, &mocks.Client{}, cfg, zap.NewNop()).refresh)
	cfg.GitHubApp.AppID, cfg.GitHubApp.PrivateKeyB64 = "1", "k"
	assert.NotNil(t, newTierPushSink(githubmocks.NewSink(t), nil, &mocks.Client{}, cfg, zap.NewNop()).refresh)
	assert.Nil(t, newTierPushSink(githubmocks.NewSink(t), nil, nil, cfg, zap.NewNop()).refresh)
}
