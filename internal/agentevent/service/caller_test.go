package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"iamhero.dev/internal/agentevent/model"
	"iamhero.dev/pkg/actor"
)

// Every event is posted with the token "tok".
func TestNameCaller(t *testing.T) {
	ctx := actor.Set(context.Background(), actor.Actor{ID: "tok", Type: actor.TypeAgent})
	known := &model.Session{TokenID: "tok", MCPCallers: []string{"tok#7-100-5"}}
	for name, tc := range map[string]struct {
		sess          *model.Session
		says          string
		token, caller string
	}{
		"the first event":                 {nil, "7-100-5", "tok", "tok#7-100-5"},
		"a session from before the rule":  {&model.Session{}, "7-100-5", "tok", "tok#7-100-5"},
		"an older plugin":                 {nil, "7-100", "tok", ""},
		"already recorded: no write":      {known, "7-100-5", "", ""},
		"resumed in a new process":        {known, "7-200-6", "tok", "tok#7-200-6"},
		"the same pid in a later process": {known, "7-100-6", "tok", "tok#7-100-6"},
		"a session of another token":      {&model.Session{TokenID: "other"}, "7-100-5", "", ""},
	} {
		upd := &model.SessionUpdate{}
		nameCaller(ctx, tc.sess, &model.Hook{MCPSession: tc.says}, upd)
		assert.Equal(t, tc.token, upd.TokenID, name)
		assert.Equal(t, tc.caller, upd.MCPCaller, name)
	}
}
