package service_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/areascope"
	"iamhero.dev/pkg/errx"
)

// scopedTo narrows ctx to one project, like a token limited to an area.
func scopedTo(ctx context.Context, project bson.ObjectID) context.Context {
	return areascope.With(ctx, &areascope.Scope{Areas: []string{"x"}, ProjectIDs: []bson.ObjectID{project}})
}

func assertKind(t *testing.T, err error, kind errx.Kind) {
	t.Helper()
	require.Error(t, err)
	var xe *errx.Error
	require.True(t, errors.As(err, &xe), "want an errx error, got %v", err)
	assert.Equal(t, kind, xe.Kind())
}

// A limited caller who can see one task of a two-task session reads only that
// task's turns, with or without ?whole=1 (HERO-264).
func TestTranscript_ScopedCallerNeverGetsOutOfAreaTurns(t *testing.T) {
	r := newRig(t)
	r.at(t, 0, hook("PostToolUse", model.ToolClaimTask, "HERO-1"))
	r.at(t, 10, hook("PostToolUse", model.ToolReleaseTask, "HERO-1"))
	r.at(t, 12, hook("PostToolUse", model.ToolClaimTask, "HERO-2"))
	r.at(t, 30, hook("SessionEnd", "", ""))
	r.save(t, user(1, "a1"), user(5, "a2"), user(13, "b1"), user(20, "b2"))
	scoped := scopedTo(r.ctx, r.a.ProjectID)

	for _, q := range []model.TurnsQuery{
		{SessionID: "s1"},
		{SessionID: "s1", Whole: true},
		{SessionID: "s1", TaskKey: "HERO-1", Whole: true},
	} {
		p, err := r.tr.Turns(scoped, &q)
		require.NoError(t, err)
		assert.Equal(t, []string{"a1", "a2"}, texts(p), "%+v", q)
	}

	// An unrestricted caller still reads the whole session.
	p, err := r.tr.Turns(r.ctx, &model.TurnsQuery{SessionID: "s1"})
	require.NoError(t, err)
	assert.Equal(t, []string{"a1", "a2", "b1", "b2"}, texts(p))
}
