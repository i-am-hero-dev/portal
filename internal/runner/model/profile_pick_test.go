package model

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestRunner_CheckProfile(t *testing.T) {
	r := &Runner{Name: "mac", Status: Status{}}
	require.NoError(t, r.CheckProfile("anything"), "an older runner that reports no profiles is trusted")

	r.Status.Profiles = []Profile{
		{Name: "personal", Exists: true, Default: true},
		{Name: "work", Exists: true},
		{Name: "old", Exists: false},
	}
	require.NoError(t, r.CheckProfile(""))
	require.NoError(t, r.CheckProfile("work"))
	assert.ErrorContains(t, r.CheckProfile("old"), `the folder of the Claude profile "old" is gone on mac`)
	assert.ErrorContains(t, r.CheckProfile("nope"), `mac has no Claude profile named "nope"`)

	r.Status.Profiles[0].Exists = false
	assert.ErrorContains(t, r.CheckProfile(""), `the folder of the default Claude profile "personal" is gone on mac`)
	require.NoError(t, r.CheckProfile("work"), "another login still starts")
}

func TestProfileNameRe(t *testing.T) {
	for _, ok := range []string{"work", "Work 2", "a.b-c_d"} {
		assert.True(t, ProfileNameRe.MatchString(ok), ok)
	}
	for _, bad := range []string{"", "../x", "-x", " x", "a/b", "x\n"} {
		assert.False(t, ProfileNameRe.MatchString(bad), bad)
	}
}

func TestCleanProfiles_KeepsDefault(t *testing.T) {
	got := CleanProfiles([]Profile{{Name: "a", Exists: true, Default: true}, {Name: "b", Exists: true}})
	require.Len(t, got, 2)
	assert.True(t, got[0].Default)
	assert.False(t, got[1].Default)
}
