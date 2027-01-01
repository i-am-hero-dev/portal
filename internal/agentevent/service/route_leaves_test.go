package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/mocks"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	projectmodel "iamhero.dev/internal/project/model"
)

// What leaves with a repo goes before the repo does, and an error keeps the
// repo. A folder takes nothing along.
func TestRoutes_WhatLeavesWithARepo(t *testing.T) {
	project, rid := bson.NewObjectID(), bson.NewObjectID()
	broken := errors.New("ticks not written")
	for name, tc := range map[string]struct {
		kind  string
		err   error
		asked int
	}{
		"a repo":                 {model.RouteGitRemote, nil, 1},
		"a repo, the step fails": {model.RouteGitRemote, broken, 1},
		"a folder":               {model.RouteCwdPrefix, broken, 0},
	} {
		t.Run(name, func(t *testing.T) {
			routes, projects := mocks.NewRouteStorage(t), mocks.NewProjectResolver(t)
			projects.EXPECT().GetByID(mock.Anything, project.Hex()).Return(&projectmodel.Project{ID: project}, nil)
			routes.EXPECT().ListRoutes(mock.Anything).Return([]model.Route{{ID: rid, ProjectID: project, Kind: tc.kind, Pattern: "github.com/acme/demo"}}, nil)
			asked, keeps := 0, tc.asked > 0 && tc.err != nil
			if !keeps {
				routes.EXPECT().DeleteRoute(mock.Anything, project, rid).Run(func(context.Context, bson.ObjectID, bson.ObjectID) {
					require.Equal(t, tc.asked, asked, "the step runs first")
				}).Return(nil)
			}
			unused := struct {
				agentevent.ProjectSessionStorage
				agentevent.TaskResolver
			}{}
			svc, err := service.NewRouteService(service.RouteConfig{Storage: routes, Sessions: unused, Projects: projects, Tasks: unused, Logger: zap.NewNop()})
			require.NoError(t, err)
			svc.OnRepoLeaves(func(context.Context, bson.ObjectID, string) error { asked++; return tc.err })
			err = svc.DeleteRoute(t.Context(), project.Hex(), rid.Hex())
			if keeps {
				require.ErrorIs(t, err, broken)
				return
			}
			require.NoError(t, err)
		})
	}
}
