package service

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/project"
	"iamhero.dev/internal/project/model"
)

func TestApplyGTDUpdate(t *testing.T) {
	p := &model.Project{}
	typ, st, area, every := "sequential", "on_hold", "  Home ", 14
	require.NoError(t, applyGTDUpdate(t.Context(), p, &project.UpdateInput{Type: &typ, Status: &st, Area: &area, ReviewEveryDays: &every}))
	assert.Equal(t, "sequential", p.Type)
	assert.Equal(t, "on_hold", p.Status)
	assert.Equal(t, "Home", p.Area)
	assert.Equal(t, 14, p.ReviewEveryDays)

	bad, zero := "kanban", 0
	require.Error(t, applyGTDUpdate(t.Context(), p, &project.UpdateInput{Type: &bad}))
	require.Error(t, applyGTDUpdate(t.Context(), p, &project.UpdateInput{Status: &bad}))
	require.Error(t, applyGTDUpdate(t.Context(), p, &project.UpdateInput{ReviewEveryDays: &zero}))
}

func TestApplyOverview_StampsOnlyOnChange(t *testing.T) {
	p := &model.Project{}
	ov := " working on X "
	applyOverview(p, &ov)
	require.Equal(t, "working on X", p.Overview)
	require.NotNil(t, p.OverviewUpdatedAt)
	first := *p.OverviewUpdatedAt

	same := "working on X"
	applyOverview(p, &same)
	require.Equal(t, first, *p.OverviewUpdatedAt)

	applyOverview(p, nil)
	require.Equal(t, "working on X", p.Overview)

	empty := ""
	applyOverview(p, &empty)
	require.Empty(t, p.Overview)
	require.Nil(t, p.OverviewUpdatedAt)
}
