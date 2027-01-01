package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/zap"

	"iamhero.dev/internal/delivery"
	"iamhero.dev/internal/delivery/model"
)

const (
	trustHead = "1111111111111111111111111111111111111111"
	trustMain = "2222222222222222222222222222222222222222"
	trustOld  = "3333333333333333333333333333333333333333"
)

// @ci evidence needs an allowed app and a branch head or default-branch commit (HERO-263).
func TestTrustedEvidence(t *testing.T) {
	d := &model.Delivery{
		TaskKey:  "HERO-1",
		Branches: []model.Branch{{Repo: "alice/x", Name: "hero/HERO-1", LastSHA: trustHead}},
		Commits: []model.Commit{
			{Repo: "alice/x", SHA: trustMain, OnDefault: true},
			{Repo: "alice/x", SHA: trustOld},
		},
	}
	tests := []struct {
		name string
		apps []int64
		run  delivery.CheckRun
		want bool
	}{
		{"actions on the branch head", nil, delivery.CheckRun{Repo: "alice/x", SHA: trustHead, AppID: GitHubActionsAppID}, true},
		{"actions on a default-branch commit", nil, delivery.CheckRun{Repo: "alice/x", SHA: trustMain, AppID: GitHubActionsAppID}, true},
		{"repo case differs", nil, delivery.CheckRun{Repo: "AlIcE/X", SHA: trustHead, AppID: GitHubActionsAppID}, true},
		{"another app, default list", nil, delivery.CheckRun{Repo: "alice/x", SHA: trustHead, AppID: 777}, false},
		{"no app id", nil, delivery.CheckRun{Repo: "alice/x", SHA: trustHead}, false},
		{"owner's app", []int64{777}, delivery.CheckRun{Repo: "alice/x", SHA: trustHead, AppID: 777}, true},
		{"actions when the owner listed only another app", []int64{777}, delivery.CheckRun{Repo: "alice/x", SHA: trustHead, AppID: GitHubActionsAppID}, false},
		{"a commit that is no branch head and not default", nil, delivery.CheckRun{Repo: "alice/x", SHA: trustOld, AppID: GitHubActionsAppID}, false},
		{"same sha in another repo", nil, delivery.CheckRun{Repo: "alice/other", SHA: trustHead, AppID: GitHubActionsAppID}, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := &Service{cfg: Config{CIApps: tc.apps, Logger: zap.NewNop()}}
			require.Equal(t, tc.want, s.trustedEvidence(context.Background(), d, &tc.run))
		})
	}
}
