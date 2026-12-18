package owneremail_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/owneremail"
)

func TestNormalize(t *testing.T) {
	assert.Equal(t, []string{"a@x.io", "b@x.io"}, owneremail.Normalize([]string{" A@X.io ", "", "  ", "B@x.IO"}))
	assert.Empty(t, owneremail.Normalize(nil))
}

func TestIs(t *testing.T) {
	owners := []string{" Owner@Example.com", "b@x.io"}
	assert.True(t, owneremail.Is(owners, "owner@example.com"))
	assert.True(t, owneremail.Is(owners, " OWNER@example.COM "))
	assert.False(t, owneremail.Is(owners, "other@example.com"))
	assert.False(t, owneremail.Is(owners, ""), "an empty address is never an owner")
	assert.False(t, owneremail.Is([]string{"", " "}, ""), "blank list entries do not match a blank address")
	assert.False(t, owneremail.Is(nil, "owner@example.com"))
}
