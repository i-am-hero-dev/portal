package service_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/pkg/tenant"
)

// Claude Code sums up an idle session and reports a SessionStart, with no Stop after it.
func TestIngest_ACompactionStartsNoTurn(t *testing.T) {
	compact := hook("SessionStart", "", "")
	compact["source"] = "compact"
	resume := hook("SessionStart", "", "")
	resume["source"] = "resume"
	prompt, stop := hook("UserPromptSubmit", "", ""), hook("Stop", "", "")
	for name, c := range map[string]struct {
		events           []map[string]any
		rests, untouched bool
	}{
		"after the end of a turn": {[]map[string]any{prompt, stop, compact}, true, false},
		"in a turn":               {[]map[string]any{prompt, compact}, false, false},
		"a prompt after it":       {[]map[string]any{prompt, stop, compact, prompt}, false, false},
		"never given work":        {[]map[string]any{hook("SessionStart", "", ""), compact}, false, true},
		"a resume still reopens":  {[]map[string]any{prompt, stop, resume}, false, false},
	} {
		store := newMemStore()
		svc := newSvc(t, store)
		for _, e := range c.events {
			ingest(tenant.Set(context.Background(), "u1"), t, svc, e)
		}
		s := store.sessions["s1"]
		assert.Equal(t, c.rests, s.EndedAt != nil, name)
		assert.Equal(t, c.untouched, s.Untouched(), name)
	}
}
