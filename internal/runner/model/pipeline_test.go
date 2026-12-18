package model

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestHasPipeline_OldRunnerHasOnlyTheDefault(t *testing.T) {
	old := &Runner{}
	require.True(t, old.HasPipeline("auto@v1"))
	require.False(t, old.HasPipeline("review@v1"))
	require.Equal(t, []string{"auto@v1"}, RunnerPipelines(old))

	nw := &Runner{Status: Status{Pipelines: []string{"auto@v1", "review@v1"}}}
	require.True(t, nw.HasPipeline("review@v1"))
	require.False(t, nw.HasPipeline("auto@v2"))
}

func TestPipelineOf(t *testing.T) {
	require.Equal(t, "auto@v1", PipelineOf(&Run{Mode: ModeAuto}), "older auto runs")
	require.Equal(t, "review@v1", PipelineOf(&Run{Mode: ModeAuto, Pipeline: "review@v1"}))
	require.Empty(t, PipelineOf(&Run{Mode: ModeTest}), "test runs have no pipeline")
	require.True(t, PipelineRe.MatchString("auto@v1"))
	require.False(t, PipelineRe.MatchString("Auto v1"))
}
