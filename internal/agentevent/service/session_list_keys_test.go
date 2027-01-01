package service

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.uber.org/zap"

	"iamhero.dev/internal/agentevent/model"
	apitokenmodel "iamhero.dev/internal/apitoken/model"
)

func TestMarkRights(t *testing.T) {
	rows := func() []model.SessionRow {
		return []model.SessionRow{
			{Session: model.Session{TokenID: "lead"}, ProjectsKnown: true},
			{Session: model.Session{TokenID: "gone-key"}, ProjectsKnown: true},
			{ProjectsKnown: true}, // the hook came before its key was recorded
		}
	}
	l := (&SessionList{log: zap.NewNop()}).WithKeys(func(context.Context) (map[string]apitokenmodel.Rights, error) {
		return map[string]apitokenmodel.Rights{"lead": {Role: "Technical lead", Reviews: true}}, nil
	})
	got := rows()
	rights, unread := l.readKeys(t.Context())
	l.markKeys(got, rights, unread)

	assert.Equal(t, []bool{true, false, false}, []bool{got[0].NoWork, got[0].NoReview, got[0].KeyUnknown})
	assert.Equal(t, "Technical lead", got[0].KeyRole)
	for _, r := range got[1:] {
		assert.Equal(t, []bool{true, true, true}, []bool{r.NoWork, r.NoReview, r.KeyUnknown})
		assert.True(t, r.ProjectsKnown)
	}

	l.WithKeys(func(context.Context) (map[string]apitokenmodel.Rights, error) { return nil, errors.New("away") })
	got = rows()
	rights, unread = l.readKeys(t.Context())
	l.markKeys(got, rights, unread)
	assert.False(t, got[0].ProjectsKnown, "what the keys may do is not known: nothing goes out")
	assert.True(t, got[0].NoWork && got[0].NoReview)
}
