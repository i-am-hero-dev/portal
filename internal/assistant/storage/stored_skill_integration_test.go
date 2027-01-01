//go:build integration

package storage_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/assistant"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/utc"
)

type skillSourceFunc func(context.Context) (string, error)

func (f skillSourceFunc) SkillText(ctx context.Context) (string, error) { return f(ctx) }

func TestStoredSkill_UsesOldCopyDuringFailedRefresh(t *testing.T) {
	ctx, ses := context.Background(), dockermongo.OwnDatabase(t)
	s := assistant.NewStoredSkill(ses, "prd")
	for _, version := range []string{"first", "second"} {
		require.NoError(t, s.Refresh(ctx, skillSourceFunc(func(context.Context) (string, error) { return version, nil })))
		stored, readErr := s.SkillText(ctx)
		require.NoError(t, readErr)
		require.Equal(t, version, stored)
	}
	require.ErrorContains(t, s.Refresh(ctx, skillSourceFunc(func(context.Context) (string, error) { return "", nil })), "empty at its source")

	s = assistant.NewStoredSkill(ses, "aged")
	_, err := ses.Collection("platform_skills").InsertOne(ctx, bson.M{
		"_id": "aged", "text": "stored instructions", "refreshedAt": utc.Now().Add(-48 * time.Hour),
	})
	require.NoError(t, err)
	text, err := s.SkillText(ctx)
	require.NoError(t, err)
	require.Equal(t, "stored instructions", text)

	err = s.Refresh(ctx, skillSourceFunc(func(context.Context) (string, error) {
		return "", errors.New("GitHub unavailable")
	}))
	require.ErrorContains(t, err, "GitHub unavailable")
	text, err = s.SkillText(ctx)
	require.NoError(t, err)
	require.Equal(t, "stored instructions", text)
}
