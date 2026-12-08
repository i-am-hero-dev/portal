package seed

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
)

func TestMigration_db(t *testing.T) {
	t.Run("defaults to mongodb", func(t *testing.T) {
		m := Migration{Version: 1, Description: "test"}
		assert.Equal(t, "mongodb", m.db())
	})

	t.Run("returns explicit database", func(t *testing.T) {
		m := Migration{Version: 1, Description: "test", Database: "neo4j"}
		assert.Equal(t, "neo4j", m.db())
	})
}

func TestRunner_Register(t *testing.T) {
	r := &Runner{log: zap.NewNop()}
	r.Register(Migration{Version: 3, Description: "third"})
	r.Register(Migration{Version: 1, Description: "first"})

	require.Len(t, r.migrations, 2)
	assert.Equal(t, 3, r.migrations[0].Version)
	assert.Equal(t, 1, r.migrations[1].Version)
}

func TestRunner_pendingMigrations(t *testing.T) {
	r := &Runner{}
	r.migrations = []Migration{
		{Version: 1, Description: "first"},
		{Version: 2, Description: "second"},
		{Version: 3, Description: "third"},
	}

	applied := map[int]bool{1: true, 3: true}
	pending := r.pendingMigrations(applied)

	require.Len(t, pending, 1)
	assert.Equal(t, 2, pending[0].Version)
}

func TestRunner_pendingMigrations_NoneApplied(t *testing.T) {
	r := &Runner{}
	r.migrations = []Migration{
		{Version: 1, Description: "first"},
		{Version: 2, Description: "second"},
	}

	pending := r.pendingMigrations(map[int]bool{})
	require.Len(t, pending, 2)
}

func TestRunner_pendingMigrations_AllApplied(t *testing.T) {
	r := &Runner{}
	r.migrations = []Migration{
		{Version: 1, Description: "first"},
	}

	applied := map[int]bool{1: true}
	pending := r.pendingMigrations(applied)
	assert.Empty(t, pending)
}
