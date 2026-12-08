//go:build manual_test
// +build manual_test

package mg

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMongoConnection(t *testing.T) {
	ctx := context.Background()

	ses := NewSessionBuilder("mongodb://localhost:27117", "tst_db")

	err := ses.Connect(ctx)
	assert.NoError(t, err)
}
