package mcpserver_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/internal/mcpserver"
)

func TestDispatch_ScopeOfTheInstruction(t *testing.T) {
	r := newProjectRig(t)
	cases := []struct {
		name string
		in   mcpserver.DispatchIn
		want bson.ObjectID
		fail bool
	}{
		{"project_key", mcpserver.DispatchIn{Instruction: "run the tests", ProjectKey: "FILM"}, r.film.ID, false},
		{"task key in the words", mcpserver.DispatchIn{Instruction: "whoever works on DEMO-1: run the tests"}, r.demo.ID, false},
		{"the sender's project", mcpserver.DispatchIn{Instruction: "run the tests", FromSessionID: "f1"}, r.film.ID, false},
		{"another project than the sender's", mcpserver.DispatchIn{Instruction: "run the tests", ProjectKey: "FILM", FromSessionID: "d1"}, bson.NilObjectID, true},
		{"a task of another project than the sender's", mcpserver.DispatchIn{Instruction: "FILM-2: run the tests", FromSessionID: "d1"}, bson.NilObjectID, true},
		{"a task of another project than project_key", mcpserver.DispatchIn{Instruction: "tell them about DEMO-1", ProjectKey: "FILM"}, bson.NilObjectID, true},
		{"project_key among several named", mcpserver.DispatchIn{Instruction: "DEMO-1, after FILM-2", ProjectKey: "DEMO"}, r.demo.ID, false},
		{"the sender names its own", mcpserver.DispatchIn{Instruction: "run the tests", ProjectKey: "FILM", FromSessionID: "f1"}, r.film.ID, false},
		{"about no project", mcpserver.DispatchIn{Instruction: "update the plugin"}, bson.NilObjectID, false},
		{"two projects", mcpserver.DispatchIn{Instruction: "DEMO-1 and FILM-2"}, bson.NilObjectID, true},
		{"an unknown project", mcpserver.DispatchIn{Instruction: "x", ProjectKey: "NOPE"}, bson.NilObjectID, true},
		{"an unknown sender", mcpserver.DispatchIn{Instruction: "x", FromSessionID: "gone"}, bson.NilObjectID, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r.dispatched = bson.NilObjectID
			_, _, err := mcpserver.DispatchToSessions(r.s, context.Background(), nil, c.in)
			assert.Equal(t, c.fail, err != nil, "%v", err)
			assert.Equal(t, c.want, r.dispatched)
		})
	}
}
