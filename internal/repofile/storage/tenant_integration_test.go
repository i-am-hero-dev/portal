//go:build integration

package storage_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.mongodb.org/mongo-driver/v2/bson"

	"iamhero.dev/pkg/tenant"
)

// A call without a tenant is refused: it neither panics nor touches the files of
// everybody.
func TestStore_NoTenantIsAnError(t *testing.T) {
	s, _ := newStore(t)
	alice, none, id := tenant.Set(context.Background(), "alice"), context.Background(), bson.NewObjectID()
	require.NoError(t, s.Save(alice, file(id, "a.svg"), []byte("data")))
	for name, call := range map[string]func() error{
		"List":    func() error { _, err := s.List(none, id); return err },
		"Find":    func() error { _, err := s.Find(none, id, id); return err },
		"Save":    func() error { return s.Save(none, file(id, "b.svg"), []byte("data")) },
		"Note":    func() error { return s.Note(none, file(id, "b.svg")) },
		"TaskIDs": func() error { _, err := s.TaskIDs(none); return err },
		"Has":     func() error { _, err := s.Has(none, "b1"); return err },
		"Bytes":   func() error { _, err := s.Bytes(none, "b1"); return err },
		"Forget":  func() error { return s.Forget(none, id, []string{"a.svg"}) },
		"Keep":    func() error { return s.Keep(none, id, nil) },
	} {
		require.ErrorContains(t, call(), "no tenant", name)
	}
	data, err := s.Bytes(alice, "b1")
	require.NoError(t, err)
	assert.Equal(t, "data", string(data))
}
