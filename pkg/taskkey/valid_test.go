package taskkey_test

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	projectmodel "iamhero.dev/internal/project/model"
	"iamhero.dev/pkg/taskkey"
)

// Every key the generator can produce is a valid project key and makes valid
// task keys. The cases come from the generator itself: GenerateKey for a
// range of names, then KeyCandidates for the numbered and last-resort keys
// the project service and the key migration add.
func TestValid_EveryGeneratedShape(t *testing.T) {
	names := []string{"a", "x", "hero", "iamhero.dev", "My Hero Project", "abcdefghijklmnop", "ab cd", "R2D2 robots", "Щось"}
	for _, name := range names {
		base := projectmodel.GenerateKey(name)
		for _, k := range projectmodel.KeyCandidates(base) {
			assert.True(t, taskkey.ValidProject(k), "project key %q from %q", k, name)
			for _, n := range []string{"1", "12", "999999", "123456789"} {
				assert.True(t, taskkey.Valid(k+"-"+n), "task key %q", k+"-"+n)
			}
		}
	}
	// The longest the generator reaches: 10 letters and 3 digits, or 10 letters and X.
	require.True(t, taskkey.Valid("ABCDEFGHIJ100-1"))
	require.True(t, taskkey.Valid("ABCDEFGHIJX-1"))
}

func TestValid_Refused(t *testing.T) {
	for _, s := range []string{
		"", "HERO", "HERO-", "-1", "HERO-0", "HERO-01", "HERO-1234567890", "hero-1",
		"1HERO-1", "HERO-1-2", "HERO_1", "ABCDEFGHIJK-1", "HERO1000-1", "HERO1-1", "HERO101-1", "HERO0-1", "HERO-1\n", " HERO-1",
		"HERO-1/../x", "HERO-１", "ÄB-1", "H-ERO-1", "HERO-1;rm",
	} {
		assert.False(t, taskkey.Valid(s), "%q", s)
	}
	assert.False(t, taskkey.ValidProject("HERO-1"))
	assert.False(t, taskkey.ValidProject(strings.Repeat("A", 11)))
}

func TestNormalize(t *testing.T) {
	k, ok := taskkey.Normalize("  hero-12 ")
	assert.True(t, ok)
	assert.Equal(t, "HERO-12", k)
	_, ok = taskkey.Normalize("hero")
	assert.False(t, ok)
}
