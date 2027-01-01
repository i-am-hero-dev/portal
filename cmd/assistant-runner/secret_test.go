package main

import (
	"os"
	"testing"

	"github.com/stretchr/testify/assert"
)

// HERO-335: after the secret is read, child processes no longer inherit it.
func TestTakeSecret_RemovesItFromTheEnvironment(t *testing.T) {
	t.Setenv("RUNNER_SECRET", "0123456789012345678901234")
	assert.Equal(t, "0123456789012345678901234", takeSecret())
	_, ok := os.LookupEnv("RUNNER_SECRET")
	assert.False(t, ok)
}
