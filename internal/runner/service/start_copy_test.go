package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/runner/model"
	taskmodel "iamhero.dev/internal/task/model"
)

func TestScheduledStart_OutOfTheSharedCheckout(t *testing.T) {
	rn := &model.Runner{Status: model.Status{Checkouts: []model.Checkout{{Repo: "Acme/Shop", Folder: "/srv/shop"}, {Repo: "acme/other", Folder: "/srv/other"}}}}
	for name, tt := range map[string]struct {
		folder string
		repos  []string
		copied bool
		refuse string
	}{
		"the checkout":            {folder: "/srv/shop", repos: []string{"acme/site", "acme/shop"}, copied: true},
		"a folder in it":          {folder: "/srv/shop/web", repos: []string{"acme/shop"}, copied: true},
		"in other letters":        {folder: "/srv/Shop", repos: []string{"acme/shop"}, copied: true},
		"a worktree of Claude":    {folder: "/srv/shop/.claude/worktrees/x", repos: []string{"acme/shop"}},
		"a folder with that name": {folder: "/srv/shop-2", repos: []string{"acme/shop"}},
		"another project's repo":  {folder: "/srv/other", repos: []string{"acme/shop"}, refuse: "shared checkout of acme/other"},
		"a project without repos": {folder: "/srv/shop"},
	} {
		t.Run(name, func(t *testing.T) {
			s := &ScheduledStart{Repos: func(context.Context, bson.ObjectID) ([]string, error) { return tt.repos, nil }}
			r := &model.Run{Mode: model.ModeAuto, Pipeline: model.SessionPipeline, Start: &model.RunStart{Folder: tt.folder, Prompt: "go on"}}
			err := s.outOfCheckout(t.Context(), &taskmodel.Task{}, rn, r)
			if tt.refuse != "" {
				require.ErrorContains(t, err, tt.refuse)
				require.True(t, isRefusal(err))
				return
			}
			require.NoError(t, err)
			require.Equal(t, "go on", r.FirstMessage(false))
			if !tt.copied {
				require.Equal(t, tt.folder, r.Start.Folder)
				require.Empty(t, r.Repos)
				require.True(t, r.Judged(), "the sandbox does not protect a folder of the owner")
				return
			}
			require.Empty(t, r.Start.Folder)
			require.Equal(t, []string{"acme/shop"}, r.Repos)
			require.False(t, r.Judged(), "in its own copy it works as any other session")
		})
	}
	require.Empty(t, (&model.Status{}).SharedCheckout("/srv/shop"), "an older runner names none")
}
