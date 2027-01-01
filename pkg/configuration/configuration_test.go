//go:build integration

package configuration

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestLoadDefaults(t *testing.T) {
	type TestConfiguration struct {
		VariableName1 string `env:"VALUE_ENV_1" default:"value1"`
	}

	testConfiguration := TestConfiguration{}

	c := New(nil)
	err := os.Setenv("VALUE_ENV_1", "value2")
	require.NoError(t, err, "Setenv should not return an error")

	err = c.processDefaults(&testConfiguration)
	require.NoError(t, err, "processDefaults should not return an error")
	require.Equal(t, "value1", testConfiguration.VariableName1, "processDefaults should set the default value")

	err = c.processTags(&testConfiguration)
	require.NoError(t, err, "processTags should not return an error")
	require.Equal(t, "value2", testConfiguration.VariableName1, "processTags should set the value from the environment variable")
}
