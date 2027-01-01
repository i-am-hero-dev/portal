package model_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
)

func TestCleanProfiles(t *testing.T) {
	got := model.CleanProfiles([]model.Profile{
		{Name: "  work\u202e  ", Exists: true},
		{Name: "   ", Exists: true},
		{Name: strings.Repeat("x", 100)},
	})
	assert.Equal(t, []model.Profile{{Name: "work", Exists: true}, {Name: strings.Repeat("x", model.MaxProfileName)}}, got,
		"names are repaired and clipped, empty ones dropped, the folder flag kept")
	assert.Empty(t, model.CleanProfiles(nil))
}
