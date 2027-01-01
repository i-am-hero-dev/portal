package handlers_test

import (
	"testing"

	"iamhero.dev/pkg/testfiles"
)

// Tests here run installed programs, which Go's test cache does not see.
func TestProgramsArePartOfTheResult(t *testing.T) { testfiles.Programs(t) }
