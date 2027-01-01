//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/repair/model"
)

// The lane is one per tenant, repo and pull request. A free lane is not taken by a look at
// another one.
func TestReserve_WhatIsAnotherLane(t *testing.T) {
	s := lanes(t)
	finished(t, s, look("h1", noon), "")
	before := stored(t, s)
	for name, change := range map[string]func(*model.Lane){
		"tenant": func(l *model.Lane) { l.TenantID = "bob" },
		"repo":   func(l *model.Lane) { l.Repo = "acme/blog" },
		"number": func(l *model.Lane) { l.PR = 8 },
	} {
		other := look("h1", noon)
		change(other)
		reserved(t, s, other)
		got, err := s.Get(t.Context(), other.TenantID, other.Repo, other.PR)
		require.NoError(t, err)
		assert.Equal(t, 1, got.Count, "another %s has runs of its own", name)
		assert.Equal(t, other.RunID, got.RunID)
		assert.Equal(t, before, stored(t, s), name)
	}
}

// GitHub ignores the case of a repo: it is stored in lower case and found in any.
func TestReserve_TheRepoInAnyCase(t *testing.T) {
	s := lanes(t)
	first := look("h1", noon)
	first.Repo = "Acme/Shop"
	reserved(t, s, first)
	l := stored(t, s)
	assert.Equal(t, first.RunID, l.RunID)
	assert.Equal(t, shop, l.Repo)
	other := look("h2", noon)
	other.Repo = "ACME/shop"
	ok, err := s.Reserve(t.Context(), other)
	no(t, ok, err)
	assert.Equal(t, l, stored(t, s))
}
