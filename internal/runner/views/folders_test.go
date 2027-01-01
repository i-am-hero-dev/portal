package views

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestOfflineIn_TheFirstOnlineRunnerToGoQuiet(t *testing.T) {
	now := time.Now()
	seen := func(ago time.Duration) *model.Runner {
		at := now.Add(-ago)
		return &model.Runner{LastSeenAt: &at}
	}
	require.Zero(t, offlineIn(nil, now))
	require.Zero(t, offlineIn([]*model.Runner{{}, seen(time.Hour)}, now), "never seen, or offline already")
	got := offlineIn([]*model.Runner{seen(10 * time.Second), seen(30 * time.Second), seen(time.Hour)}, now)
	require.Equal(t, model.OnlineWindow-30*time.Second, got)
}
