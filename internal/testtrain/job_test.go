package testtrain

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"
)

func good() *Job {
	return &Job{Repo: "acme/shop", SHA: strings.Repeat("a1", 20), Kind: "browser", Command: "make e2e", Limit: time.Hour, OwnerID: "alice", TaskIDs: []bson.ObjectID{bson.NewObjectID()}}
}

func TestJob_Validate(t *testing.T) {
	t.Parallel()
	require.NoError(t, good().validate())
	for name, spoil := range map[string]func(j *Job){
		"repo":             func(j *Job) { j.Repo = "acme/../shop" },
		"upper case":       func(j *Job) { j.Repo = "Acme/shop" },
		"short sha":        func(j *Job) { j.SHA = "a1b2c3" },
		"kind":             func(j *Job) { j.Kind = "Browser tests" },
		"command":          func(j *Job) { j.Command = " " },
		"no limit":         func(j *Job) { j.Limit = 0 },
		"long limit":       func(j *Job) { j.Limit = 3 * time.Hour },
		"half a second":    func(j *Job) { j.Limit = 500 * time.Millisecond },
		"part of a second": func(j *Job) { j.Limit = 1900 * time.Millisecond },
		"negative limit":   func(j *Job) { j.Limit = -time.Second },
		"no task":          func(j *Job) { j.TaskIDs = nil },
		"no owner":         func(j *Job) { j.OwnerID = "" },
	} {
		j := good()
		spoil(j)
		assert.Error(t, j.validate(), name)
	}
}

func TestReport_Validate(t *testing.T) {
	t.Parallel()
	zero, one := 0, 1
	for _, r := range []Report{{State: Running}, {State: Waiting}, {State: Broken}, {State: Passed, ExitCode: &zero}, {State: Failed, ExitCode: &one}} {
		assert.NoError(t, r.validate(), r.State)
	}
	for _, r := range []Report{{}, {State: "done"}, {State: Passed}, {State: Passed, ExitCode: &one}, {State: Failed, ExitCode: &zero}} {
		assert.Error(t, r.validate(), r.State)
	}
}

func TestEnd(t *testing.T) {
	t.Parallel()
	assert.Equal(t, "short", end("short", 10))
	assert.Equal(t, "б", end("aб", 2))
	assert.Equal(t, "", end("б", 1), "half a character is left out")
}
