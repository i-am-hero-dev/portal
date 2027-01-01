package service

import (
	"testing"

	"github.com/stretchr/testify/require"

	taskmodel "iamhero.dev/internal/task/model"
)

func TestExternalSource(t *testing.T) {
	require.Equal(t, "", externalSource(&taskmodel.Task{}))
	require.Equal(t, "email", externalSource(&taskmodel.Task{Source: &taskmodel.Source{Kind: "email", Title: "free text"}}))
	require.Equal(t, "github-issue", externalSource(&taskmodel.Task{References: []taskmodel.Reference{{SourceType: taskmodel.SourceGitHubIssue}}}))
	require.Equal(t, "", externalSource(&taskmodel.Task{References: []taskmodel.Reference{{SourceType: taskmodel.SourceOther}}}))
}
