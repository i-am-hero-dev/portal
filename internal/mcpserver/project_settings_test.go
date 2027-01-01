package mcpserver_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.mongodb.org/mongo-driver/v2/bson"
	"go.uber.org/zap"

	"iamhero.dev/internal/mcpserver"
	"iamhero.dev/internal/mcpserver/mocks"
	runnermodel "iamhero.dev/internal/runner/model"
)

// settings answers every read with this row.
func settings(t *testing.T, row *runnermodel.RunDefault, err error) *mocks.ProjectSettings {
	m := mocks.NewProjectSettings(t)
	m.EXPECT().ForProject(mock.Anything, mock.Anything).Return(row, err)
	return m
}

// A project without saved settings has them off; a failed read is not "off".
func TestProjectSettings(t *testing.T) {
	s := mcpserver.Bare(&mcpserver.Config{Logger: zap.NewNop()})
	read := func() *mcpserver.ProjectSettingsOut {
		return mcpserver.ProjectSettingsOf(s, context.Background(), bson.NewObjectID())
	}
	assert.Nil(t, read(), "a server without settings says nothing")

	s.WithProjectSettings(settings(t, nil, nil))
	assert.Equal(t, &mcpserver.ProjectSettingsOut{}, read())

	s.WithProjectSettings(settings(t, &runnermodel.RunDefault{ReviewEvery: true, DefaultRepo: "acme/shop", Danger: true}, nil))
	assert.Equal(t, &mcpserver.ProjectSettingsOut{ReviewEveryHandOver: true, DefaultRepo: "acme/shop"}, read())

	s.WithProjectSettings(settings(t, nil, errors.New("down")))
	assert.NotEmpty(t, read().Problem)
}
