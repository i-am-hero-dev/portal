package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
)

func TestProposePRD_StoresDraftForProject(t *testing.T) {
	pid := bson.NewObjectID()
	projects := projectmocks.NewService(t)
	projects.On("List", mock.Anything).Return([]*projectmodel.Project{{ID: pid, Key: "DEMO"}}, nil)
	prd := projectmocks.NewPRDService(t)
	prd.EXPECT().ProposePRD(mock.Anything, pid.Hex(), "## Why", "users").Return(&projectmodel.Project{}, nil).Once()
	s := &Server{cfg: Config{Projects: projects, PRD: prd, BaseURL: "https://hub.example"}}

	_, out, err := s.proposePRD(tenant.Set(context.Background(), "t1"), nil, ProposePRDIn{ProjectKey: "demo", PRD: "## Why", Note: "users"})
	require.NoError(t, err)
	assert.Equal(t, "draft", out.Status)
	assert.Equal(t, "https://hub.example/projects/"+pid.Hex()+"/goals", out.GoalsURL)
}

func TestProposePRD_UnknownProject(t *testing.T) {
	projects := projectmocks.NewService(t)
	projects.On("List", mock.Anything).Return([]*projectmodel.Project{}, nil)
	s := &Server{cfg: Config{Projects: projects, PRD: projectmocks.NewPRDService(t)}}
	_, _, err := s.proposePRD(tenant.Set(context.Background(), "t1"), nil, ProposePRDIn{ProjectKey: "NOPE", PRD: "x"})
	require.Error(t, err)
}
