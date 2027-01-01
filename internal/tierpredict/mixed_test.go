package tierpredict

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

func TestResolveMixed(t *testing.T) {
	set := tasktier.Builtin()
	parts := []Part{{ID: "a", Tier: "fix"}, {ID: "b", Tier: "contract"}, {ID: "c", Tier: "fix"}}
	got := resolveMixed(&Answer{Parts: parts, Reason: "UI and API"}, set)
	assert.Equal(t, "contract", got.Tier, "person check is the strictest")
	assert.Equal(t, "mixed: fix + contract, took the strictest (contract). UI and API", got.Reason)
	assert.Len(t, got.Parts, 3)
}

func TestResolveMixed_SingleTierAnswerIsUntouched(t *testing.T) {
	a := &Answer{Tier: "fix", Reason: "r"}
	assert.Same(t, a, resolveMixed(a, tasktier.Builtin()))
}

// A person check with automerge and a part that may not auto-merge cannot be
// covered by one tier of this set: no tier is predicted, which gates hold on.
func TestResolveMixed_NoTierCoversAllParts(t *testing.T) {
	set := tasktier.Set{
		{Name: "addition"},
		{Name: "person-auto", PersonCheck: true, Automerge: true},
	}
	got := resolveMixed(&Answer{Parts: []Part{{ID: "a", Tier: "addition"}, {ID: "b", Tier: "person-auto"}}, Reason: "r"}, set)
	assert.Equal(t, "", got.Tier)
	assert.Contains(t, got.Reason, "none is predicted")
}
