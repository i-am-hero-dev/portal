package runnercli

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// S2: only registered pipelines are found; an unknown version is an error,
// never a silent fallback to another pipeline.
func TestLookupPipeline(t *testing.T) {
	p, err := lookupPipeline("auto@v1")
	require.NoError(t, err)
	require.NotNil(t, p)

	_, err = lookupPipeline("auto@v2")
	require.ErrorIs(t, err, errUnknownPipeline)
	require.ErrorContains(t, err, `"auto@v2" (this runner has [auto@v1 check@v1 check@v2 review@v1])`)
	require.Equal(t, []string{"auto@v1", "check@v1", "check@v2", "review@v1"}, pipelineNames())
}

// Defence in depth: a leased auto run asking for a pipeline this binary does
// not have is refused before anything is prepared.
func TestWork_RefusesAnUnknownPipeline(t *testing.T) {
	hub := &scriptHub{folders: map[string]bool{}}
	l := newLoop(t, hub.mock(t))
	l.work(context.Background(), &proto.Run{ID: "0123456789abcdef01234567", TaskKey: "HERO-1", Mode: model.ModeAuto, Pipeline: "review@v9"})
	require.Equal(t, []string{model.RunExited}, hub.reports, "refused at once, no preparing")
	require.Len(t, hub.errs, 1)
	require.Contains(t, hub.errs[0], `unknown pipeline "review@v9"`)
}

func TestRunPipeline_DefaultsToAutoV1(t *testing.T) {
	require.Equal(t, "auto@v1", runPipeline(&proto.Run{}))
	require.Equal(t, "x@v2", runPipeline(&proto.Run{Pipeline: "x@v2"}))
}
