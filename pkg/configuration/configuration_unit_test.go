package configuration

import (
	"reflect"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNew(t *testing.T) {
	t.Run("creates configurator with nil config", func(t *testing.T) {
		c := New(nil)
		assert.NotNil(t, c)
		assert.NotNil(t, c.Config)
	})

	t.Run("sets default auto reload interval", func(t *testing.T) {
		c := New(&Config{AutoReload: true})
		assert.Equal(t, time.Second, c.AutoReloadInterval)
	})
}

func TestProcessDefaults(t *testing.T) {
	type SimpleConfig struct {
		StringField   string        `default:"default_value"`
		IntField      int           `default:"42"`
		BoolField     bool          `default:"true"`
		DurationField time.Duration `default:"5s"`
	}

	t.Run("sets default string value", func(t *testing.T) {
		cfg := SimpleConfig{}
		c := New(nil)

		err := c.processDefaults(&cfg)
		require.NoError(t, err)
		assert.Equal(t, "default_value", cfg.StringField)
	})

	t.Run("sets default int value", func(t *testing.T) {
		cfg := SimpleConfig{}
		c := New(nil)

		err := c.processDefaults(&cfg)
		require.NoError(t, err)
		assert.Equal(t, 42, cfg.IntField)
	})

	t.Run("sets default bool value", func(t *testing.T) {
		cfg := SimpleConfig{}
		c := New(nil)

		err := c.processDefaults(&cfg)
		require.NoError(t, err)
		assert.True(t, cfg.BoolField)
	})

	t.Run("sets default duration value", func(t *testing.T) {
		cfg := SimpleConfig{}
		c := New(nil)

		err := c.processDefaults(&cfg)
		require.NoError(t, err)
		assert.Equal(t, 5*time.Second, cfg.DurationField)
	})

	t.Run("does not override existing values", func(t *testing.T) {
		cfg := SimpleConfig{StringField: "existing"}
		c := New(nil)

		err := c.processDefaults(&cfg)
		require.NoError(t, err)
		assert.Equal(t, "existing", cfg.StringField)
	})
}

func TestProcessTags_EnvOverridesDefault(t *testing.T) {
	type Config struct {
		Port string `env:"TEST_PORT" default:"8080"`
	}

	t.Setenv("TEST_PORT", "9090")

	cfg := Config{}
	c := New(nil)

	err := c.processDefaults(&cfg)
	require.NoError(t, err)
	assert.Equal(t, "8080", cfg.Port)

	err = c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, "9090", cfg.Port)
}

func TestProcessTags_RequiredField(t *testing.T) {
	type Config struct {
		RequiredField string `env:"TEST_REQUIRED" required:"true"`
	}

	t.Setenv("TEST_REQUIRED", "")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "RequiredField is required, but blank")
}

func TestProcessTags_NestedStruct(t *testing.T) {
	type DatabaseConfig struct {
		Host string `env:"TEST_DB_HOST" default:"localhost"`
		Port int    `env:"TEST_DB_PORT" default:"5432"`
	}

	type Config struct {
		Database DatabaseConfig
	}

	cfg := Config{}
	c := New(nil)

	err := c.processDefaults(&cfg)
	require.NoError(t, err)

	err = c.processTags(&cfg)
	require.NoError(t, err)

	assert.Equal(t, "localhost", cfg.Database.Host)
	assert.Equal(t, 5432, cfg.Database.Port)
}

func TestProcessTags_BoolParsing(t *testing.T) {
	type Config struct {
		Enabled bool `env:"TEST_ENABLED"`
	}

	testCases := []struct {
		envValue string
		expected bool
	}{
		{"true", true},
		{"True", true},
		{"TRUE", true},
		{"1", true},
		{"yes", true},
		{"false", false},
		{"False", false},
		{"FALSE", false},
		{"0", false},
		{"f", false},
		{"", false},
	}

	for _, tc := range testCases {
		t.Run("env="+tc.envValue, func(t *testing.T) {
			t.Setenv("TEST_ENABLED", tc.envValue)

			cfg := Config{}
			c := New(nil)

			err := c.processTags(&cfg)
			require.NoError(t, err)

			if tc.envValue != "" {
				assert.Equal(t, tc.expected, cfg.Enabled)
			}
		})
	}
}

func TestLoad_DefaultsAndEnv(t *testing.T) {
	type Config struct {
		Host string `env:"TEST_LOAD_HOST" default:"localhost"`
		Port int    `env:"TEST_LOAD_PORT" default:"8080"`
	}

	cfg := Config{}
	c := New(nil)

	err := c.Load(&cfg)
	require.NoError(t, err)

	assert.Equal(t, "localhost", cfg.Host)
	assert.Equal(t, 8080, cfg.Port)
}

func TestLoad_EnvOverridesDefault(t *testing.T) {
	type Config struct {
		Host string `env:"TEST_LOAD_HOST2" default:"localhost"`
	}

	t.Setenv("TEST_LOAD_HOST2", "production.example.com")

	cfg := Config{}
	c := New(nil)

	err := c.Load(&cfg)
	require.NoError(t, err)

	assert.Equal(t, "production.example.com", cfg.Host)
}

func TestProcessDefaults_NonStructInput(t *testing.T) {
	// processDefaults must reject non-struct inputs with a clear error message
	// because reflection over non-struct kinds would panic without this guard.
	c := New(nil)

	notAStruct := "just a string"
	err := c.processDefaults(&notAStruct)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid config, should be struct")
}

func TestProcessTags_NonStructInput(t *testing.T) {
	// processTags mirrors the same guard as processDefaults — both functions
	// require a pointer to a struct in order to iterate over fields safely.
	c := New(nil)

	notAStruct := 42
	err := c.processTags(&notAStruct)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "invalid config, should be struct")
}

func TestProcessDefaults_PointerField(t *testing.T) {
	// Pointer fields should be handled without panicking. The function must
	// skip or dereference pointer fields rather than treating them as scalars.
	type Config struct {
		Name *string `default:"ptr-default"`
	}

	cfg := Config{}
	c := New(nil)

	// We only verify that the call does not panic and returns no error.
	// Pointer field default injection behaviour depends on the implementation.
	err := c.processDefaults(&cfg)
	require.NoError(t, err)
}

func TestProcessTags_DurationFromEnv(t *testing.T) {
	// When an env var contains a duration string (e.g. "10s"), processTags must
	// unmarshal it into a time.Duration field via the yaml.Unmarshal default path.
	type Config struct {
		Timeout time.Duration `env:"TEST_DURATION_FIELD"`
	}

	t.Setenv("TEST_DURATION_FIELD", "30s")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, 30*time.Second, cfg.Timeout)
}

func TestProcessTags_IntFromEnv(t *testing.T) {
	// Integer fields go through the yaml.Unmarshal default branch in processTags.
	type Config struct {
		Workers int `env:"TEST_INT_FIELD"`
	}

	t.Setenv("TEST_INT_FIELD", "16")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, 16, cfg.Workers)
}

func TestProcessTags_IntFromEnv_InvalidValue(t *testing.T) {
	// When yaml.Unmarshal fails (e.g. "abc" into int), processTags must return an error.
	type Config struct {
		Workers int `env:"TEST_INT_INVALID"`
	}

	t.Setenv("TEST_INT_INVALID", "not-a-number")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.Error(t, err)
}

func TestProcessTags_AutoGeneratedEnvName(t *testing.T) {
	// When no `env` tag is present, processTags auto-generates env names from the
	// field name. It tries both the raw joined name and its uppercase variant.
	type Config struct {
		AppPort string
	}

	t.Setenv("APPPORT", "3000")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, "3000", cfg.AppPort)
}

func TestProcessTags_PrefixTag(t *testing.T) {
	// getPrefixForStruct returns the existing prefixes unchanged when the field
	// is anonymous with anonymous:"true" tag, otherwise it appends the field name.
	type Inner struct {
		Value string `env:"TEST_PREFIX_INNER_VALUE"`
	}

	type Config struct {
		Inner `anonymous:"true"`
	}

	t.Setenv("TEST_PREFIX_INNER_VALUE", "hello")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, "hello", cfg.Value)
}

func TestProcessTags_NestedStructAutoEnv(t *testing.T) {
	// When a nested struct field has no `env` tag, processTags uses the struct
	// field name as prefix for child fields, generating env names like "Database_Host".
	type DB struct {
		Host string
	}

	type Config struct {
		Database DB
	}

	t.Setenv("DATABASE_HOST", "db.example.com")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, "db.example.com", cfg.Database.Host)
}

func TestProcessDefaults_NestedStructDefaults(t *testing.T) {
	// processDefaults must recurse into nested structs and apply their defaults.
	type Inner struct {
		Timeout time.Duration `default:"10s"`
		Retries int           `default:"3"`
	}

	type Config struct {
		Inner Inner
	}

	cfg := Config{}
	c := New(nil)

	err := c.processDefaults(&cfg)
	require.NoError(t, err)
	assert.Equal(t, 10*time.Second, cfg.Inner.Timeout)
	assert.Equal(t, 3, cfg.Inner.Retries)
}

func TestLoad_RequiredFieldMissing(t *testing.T) {
	// Load must return an error when a required field has no value from either
	// defaults or environment variables.
	type Config struct {
		APIKey string `env:"TEST_LOAD_REQUIRED_KEY" required:"true"`
	}

	cfg := Config{}
	c := New(nil)

	err := c.Load(&cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "APIKey is required, but blank")
}

func TestLoad_NonStructInput(t *testing.T) {
	// Load must return a wrapped error when given a non-struct input.
	c := New(nil)

	s := "not a struct"
	err := c.Load(&s)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "process defaults config error")
}

func TestProcessTags_SliceOfStructsFromEnv(t *testing.T) {
	// When a slice field is empty, processTags uses a deferred function to
	// populate it by probing indexed env vars (e.g. Items_0_Name, Items_1_Name).
	// The deferred func only runs if configValue is non-zero, so we include a
	// non-zero marker field.
	type Item struct {
		Name string
	}

	type Config struct {
		Marker string `env:"TEST_SLICE_MARKER"`
		Items  []Item
	}

	t.Setenv("TEST_SLICE_MARKER", "present")
	t.Setenv("ITEMS_0_NAME", "first")
	t.Setenv("ITEMS_1_NAME", "second")

	cfg := Config{}
	c := New(nil)

	err := c.processTags(&cfg)
	require.NoError(t, err)
	require.Len(t, cfg.Items, 2)
	assert.Equal(t, "first", cfg.Items[0].Name)
	assert.Equal(t, "second", cfg.Items[1].Name)
}

func TestProcessTags_SliceOfStructsPrePopulated(t *testing.T) {
	// When a slice already has elements, processTags recurses into each element
	// using indexed prefixes rather than the deferred population path.
	type Item struct {
		Name string
	}

	type Config struct {
		Items []Item
	}

	cfg := Config{Items: []Item{{}, {}}}
	c := New(nil)

	t.Setenv("ITEMS_0_NAME", "alpha")
	t.Setenv("ITEMS_1_NAME", "beta")

	err := c.processTags(&cfg)
	require.NoError(t, err)
	assert.Equal(t, "alpha", cfg.Items[0].Name)
	assert.Equal(t, "beta", cfg.Items[1].Name)
}

func TestGetPrefixForStruct_NonAnonymous(t *testing.T) {
	// Non-anonymous fields append their name to the prefix list.
	field := reflect.StructField{Name: "Database"}
	result := getPrefixForStruct([]string{"App"}, &field)
	assert.Equal(t, []string{"App", "Database"}, result)
}

func TestGetPrefixForStruct_AnonymousWithTag(t *testing.T) {
	// Anonymous fields with anonymous:"true" tag preserve existing prefixes.
	field := reflect.StructField{
		Name:      "BaseConfig",
		Anonymous: true,
		Tag:       `anonymous:"true"`,
	}
	result := getPrefixForStruct([]string{"App"}, &field)
	assert.Equal(t, []string{"App"}, result)
}

func TestGetPrefixForStruct_AnonymousWithoutTag(t *testing.T) {
	// Anonymous fields without the anonymous:"true" tag still append the name.
	field := reflect.StructField{
		Name:      "BaseConfig",
		Anonymous: true,
	}
	result := getPrefixForStruct([]string{"App"}, &field)
	assert.Equal(t, []string{"App", "BaseConfig"}, result)
}

func TestProcessDefaults_YAMLUnmarshalError(t *testing.T) {
	// When a `default` tag value cannot be unmarshalled into the target field
	// type (e.g. "not-a-number" into an int), processDefaults must surface the
	// yaml unmarshal error rather than silently producing a zero value.
	type Config struct {
		Count int `default:"not-a-number"` //nolint:revive // intentional type mismatch to test error handling
	}

	cfg := Config{}
	c := New(nil)

	err := c.processDefaults(&cfg)
	require.Error(t, err)
}
