//go:build integration

package storage_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/rulescheck/storage"
	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/faults"
)

// Another machine takes the job between the write of an error and the answer to it.
func TestReport_ErrorTakenAgainBeforeTheAnswer(t *testing.T) {
	ses := dockermongo.OwnDatabase(t)
	plain := storage.New(ses)
	require.NoError(t, plain.EnsureIndexes(t.Context()))
	f, rn := on(t, plain), machine("alice")
	f.queue(head, base)
	j := f.take(rn)

	db := faults.NewMongo(t, dockermongo.SharedURI(t), ses.Collection("rules_checks").Database().Name())
	faulty := on(t, storage.New(db.Session()))
	// writes 1 and 2 expire silent tries, 3 ends this one
	db.After("rules_checks", 3, func() { require.NotNil(t, f.take(machine("alice"))) })
	require.NoError(t, faulty.report(rn, j, proto.RulesError, "fetch failed"))
	assert.Equal(t, proto.RulesLeased, f.read(j).State)
}
