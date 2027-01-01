package service_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"go.mongodb.org/mongo-driver/v2/bson"
)

// clone copies v as a database round trip does, so no caller shares memory with a mock.
func clone[T any](t *testing.T, v *T) *T {
	out := new(T)
	raw, err := bson.Marshal(v)
	if assert.NoError(t, err) {
		assert.NoError(t, bson.Unmarshal(raw, out))
	}
	return out
}
