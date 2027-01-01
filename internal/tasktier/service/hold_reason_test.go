package service

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/tasktier"
)

// Only a tier that has auto-merge off and asks for nothing else leaves the merge to a session.
func TestSessionReason_OnlyATierWithoutAutoMerge(t *testing.T) {
	known := func(f tasktier.Flags) tasktier.Effective {
		return tasktier.Effective{Names: []string{"infra"}, Known: true, Flags: f}
	}
	for name, tc := range map[string]struct {
		eff           tasktier.Effective
		hold, session bool
	}{
		"auto-merge on":            {known(tasktier.Flags{Automerge: true}), false, false},
		"auto-merge off":           {known(tasktier.Flags{}), false, true},
		"off, and a person checks": {known(tasktier.Flags{PersonCheck: true}), true, false},
		"must be split":            {known(tasktier.Flags{Split: true}), true, false},
		"no tier":                  {tasktier.Effective{}, true, false},
		"a tier that is gone":      {tasktier.Effective{Names: []string{"old"}, NotInSet: []string{"old"}}, true, false},
	} {
		t.Run(name, func(t *testing.T) {
			hold, session := holdReason(&tc.eff, &tasktier.Classification{}), sessionReason(&tc.eff, &tasktier.Classification{})
			assert.Equal(t, tc.hold, hold != "", hold)
			assert.Equal(t, tc.session, session != "", session)
		})
	}
}
