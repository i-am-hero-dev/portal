//go:build integration

package storage_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/taskpr/storage"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/tenant"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

func TestPolicies_WhatARepoAskedLast(t *testing.T) {
	container, err := dockermongo.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = container.Stop() })
	ses := container.Session("test_pr_policies")
	require.NoError(t, ses.Connect(t.Context()))
	s := storage.NewPolicies(ses)
	require.NoError(t, s.EnsureIndexes(t.Context()))
	alice, bob := tenant.Set(t.Context(), "alice"), tenant.Set(t.Context(), "bob")

	_, known, err := s.Asked(alice, "acme/docs")
	require.NoError(t, err)
	assert.False(t, known, "never read")
	require.NoError(t, s.Keep(alice, "acme/docs", false))
	got, known, err := s.Asked(alice, "acme/docs")
	require.NoError(t, err)
	assert.True(t, known, "read, and it asks for none")
	assert.False(t, got)

	for _, asks := range []bool{true, true, false, true} {
		require.NoError(t, s.Keep(alice, "acme/app", asks))
		last, read, askErr := s.Asked(alice, "acme/app")
		require.NoError(t, askErr)
		assert.True(t, read)
		assert.Equal(t, asks, last)
	}
	_, known, err = s.Asked(bob, "acme/app")
	require.NoError(t, err)
	assert.False(t, known, "another tenant")
	_, _, err = s.Asked(t.Context(), "acme/app")
	require.Error(t, err, "no tenant")
	require.Error(t, s.Keep(t.Context(), "acme/app", true), "no tenant")
}
