package mcpserver

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/project"
	projectmocks "iamhero.dev/internal/project/mocks"
	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/tenant"
)

// fakePRD records proposals; the other methods are not used by MCP.
type fakePRD struct {
	project.PRDService
	projectID, text, note string
}

func (f *fakePRD) ProposePRD(_ context.Context, projectID, text, note string) (*projectmodel.Project, error) {
	f.projectID, f.text, f.note = projectID, text, note
	return &projectmodel.Project{}, nil
}

func TestProposePRD_StoresDraftForProject(t *testing.T) {
	pid := bson.NewObjectID()
	projects := projectmocks.NewService(t)
	projects.On("List", mock.Anything).Return([]*projectmodel.Project{{ID: pid, Key: "DEMO"}}, nil)
	prd := &fakePRD{}
	s := &Server{cfg: Config{Projects: projects, PRD: prd, BaseURL: "https://hub.example"}}

	_, out, err := s.proposePRD(tenant.Set(context.Background(), "t1"), nil, ProposePRDIn{ProjectKey: "demo", PRD: "## Why", Note: "users"})
	require.NoError(t, err)
	assert.Equal(t, "draft", out.Status)
	assert.Equal(t, "https://hub.example/projects/"+pid.Hex()+"/goals", out.GoalsURL)
	assert.Equal(t, pid.Hex(), prd.projectID)
	assert.Equal(t, "## Why", prd.text)
	assert.Equal(t, "users", prd.note)
}

func TestProposePRD_UnknownProject(t *testing.T) {
	projects := projectmocks.NewService(t)
	projects.On("List", mock.Anything).Return([]*projectmodel.Project{}, nil)
	s := &Server{cfg: Config{Projects: projects, PRD: &fakePRD{}}}
	_, _, err := s.proposePRD(tenant.Set(context.Background(), "t1"), nil, ProposePRDIn{ProjectKey: "NOPE", PRD: "x"})
	require.Error(t, err)
}
