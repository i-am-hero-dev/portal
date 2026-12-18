package model_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/runner/model"
)

func TestMaskEmail(t *testing.T) {
	assert.Equal(t, "a***@example.com", model.MaskEmail("alice@example.com"))
	assert.Equal(t, "***@example.com", model.MaskEmail("@example.com"))
	assert.Equal(t, "a***@example.com", model.MaskEmail("a***@example.com"), "masking twice changes nothing")
	assert.Equal(t, "no address here", model.MaskEmail("no address here"))
}

func TestMaskEmails_InsideText(t *testing.T) {
	assert.Equal(t, "a***@example.com's Organization", model.MaskEmails("alice@example.com's Organization"))
	assert.Equal(t, "Acme Corp", model.MaskEmails("Acme Corp"))
	assert.Equal(t, "x: a***@e.org and b***@f.org", model.MaskEmails("x: ann@e.org and bob@f.org"))
}

// The hub masks again whatever the runner sent: a raw address never reaches
// the database or a page.
func TestCleanProfiles_MasksAddressesAndKeepsLoginKnown(t *testing.T) {
	got := model.CleanProfiles([]model.Profile{
		{Name: "a", Exists: true, Login: "in", Email: "alice@example.com", Org: "alice@example.com's Organization", Plan: "max"},
		{Name: "b", Exists: true, Login: "maybe"},
	})
	assert.Equal(t, model.Profile{Name: "a", Exists: true, Login: "in", Email: "a***@example.com", Org: "a***@example.com's Organization", Plan: "max"}, got[0])
	assert.Empty(t, got[1].Login, "an unknown login state is dropped")
}
