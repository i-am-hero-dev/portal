package service_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/agentevent"
	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/internal/agentevent/service"
	"iamhero.dev/pkg/errx"
)

// titleStore records SetTitle calls for one known session.
type titleStore struct {
	agentevent.RecentSessionStorage
	got []string
}

func (s *titleStore) SetTitle(_ context.Context, sid, title string) error {
	if sid != "s1" {
		return agentevent.ErrSessionNotFound
	}
	s.got = append(s.got, title)
	return nil
}

func TestSessionList_SetTitle(t *testing.T) {
	store := &titleStore{}
	l, err := service.NewSessionList(store, func() time.Time { return time.Time{} })
	require.NoError(t, err)
	ctx := context.Background()

	require.NoError(t, l.SetTitle(ctx, "s1", "  Login   bug \n"))
	require.NoError(t, l.SetTitle(ctx, "s1", "   "))
	assert.Equal(t, []string{"Login bug", ""}, store.got, "spaces folded; blank clears")

	err = l.SetTitle(ctx, "s1", strings.Repeat("x", model.MaxSessionTitle+1))
	assert.Equal(t, 422, errx.HTTPStatus(err))
	assert.Equal(t, 404, errx.HTTPStatus(l.SetTitle(ctx, "other", "x")))
}
