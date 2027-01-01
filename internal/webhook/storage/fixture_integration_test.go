//go:build integration

package storage_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/webhook"
	"iamhero.dev/pkg/dockertool/dockermongo"
	"iamhero.dev/pkg/mg"
)

func TestMain(m *testing.M) { os.Exit(dockermongo.Main(m)) }

// newStore is a store on a database of its own, with its indexes.
func newStore(t *testing.T) (*webhook.Storage, *mg.Session) {
	t.Helper()
	ses := dockermongo.OwnDatabase(t)
	store := webhook.NewStorage(ses)
	require.NoError(t, store.EnsureIndexes(t.Context()))
	return store, ses
}
