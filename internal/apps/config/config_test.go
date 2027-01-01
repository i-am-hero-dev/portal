package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoad_Defaults(t *testing.T) {
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "development", cfg.App.Env)
	assert.Equal(t, 3000, cfg.App.Port)
	assert.Equal(t, "mongodb://localhost:27117", cfg.Mongo.URI)
	assert.Equal(t, "iamhero", cfg.Mongo.Database)
	assert.Equal(t, "redis://localhost:6389", cfg.Redis.URI)
	assert.Equal(t, "info", cfg.Log.Level)
}

func TestLoad_InvalidPort(t *testing.T) {
	t.Setenv("APP_PORT", "invalid")
	_, err := Load()
	assert.Error(t, err)
}

func TestLoad_PortOutOfRange(t *testing.T) {
	t.Setenv("APP_PORT", "99999")
	_, err := Load()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "APP_PORT")
}

func TestLoad_CustomValues(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("APP_PORT", "8080")
	t.Setenv("LOG_LEVEL", "error")
	t.Setenv("ENCRYPTION_KEY", "01234567890123456789012345678901") // 32 bytes
	t.Setenv("MONGO_URI", "mongodb://prod-host:27017")
	t.Setenv("REDIS_URI", "redis://prod-host:6379")

	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "production", cfg.App.Env)
	assert.Equal(t, 8080, cfg.App.Port)
	assert.Equal(t, "error", cfg.Log.Level)
}

func TestLoad_ProductionRequiresEncryptionKey(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	// `make test` exports the local .env, which sets a key; clear it so the
	// test checks the missing-key case it is named after.
	t.Setenv("ENCRYPTION_KEY", "")
	_, err := Load()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "ENCRYPTION_KEY")
}

func TestLoad_ProductionRequiresNonLocalMongo(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("ENCRYPTION_KEY", "01234567890123456789012345678901")
	_, err := Load()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "MONGO_URI")
}

func TestLoad_ProductionRequiresNonLocalRedis(t *testing.T) {
	t.Setenv("APP_ENV", "production")
	t.Setenv("ENCRYPTION_KEY", "01234567890123456789012345678901")
	t.Setenv("MONGO_URI", "mongodb://prod-host:27017")
	_, err := Load()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "REDIS_URI")
}

func TestGitHubConfig_IsConfigured(t *testing.T) {
	tests := []struct {
		name     string
		cfg      GitHubConfig
		expected bool
	}{
		{"both set", GitHubConfig{ClientID: "id", ClientSecret: "secret"}, true},
		{"missing client ID", GitHubConfig{ClientSecret: "secret"}, false},
		{"missing client secret", GitHubConfig{ClientID: "id"}, false},
		{"both empty", GitHubConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.cfg.IsConfigured())
		})
	}
}

func TestGoogleConfig_IsConfigured(t *testing.T) {
	tests := []struct {
		name     string
		cfg      GoogleConfig
		expected bool
	}{
		{"both set", GoogleConfig{ClientID: "id", ClientSecret: "secret"}, true},
		{"missing client ID", GoogleConfig{ClientSecret: "secret"}, false},
		{"missing client secret", GoogleConfig{ClientID: "id"}, false},
		{"both empty", GoogleConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.cfg.IsConfigured())
		})
	}
}

func TestAppleConfig_IsConfigured(t *testing.T) {
	tests := []struct {
		name     string
		cfg      AppleConfig
		expected bool
	}{
		{"all set", AppleConfig{ClientID: "id", TeamID: "team", KeyID: "key", PrivateKeyPath: "/path"}, true},
		{"missing client ID", AppleConfig{TeamID: "team", KeyID: "key", PrivateKeyPath: "/path"}, false},
		{"missing team ID", AppleConfig{ClientID: "id", KeyID: "key", PrivateKeyPath: "/path"}, false},
		{"missing key ID", AppleConfig{ClientID: "id", TeamID: "team", PrivateKeyPath: "/path"}, false},
		{"missing private key path", AppleConfig{ClientID: "id", TeamID: "team", KeyID: "key"}, false},
		{"all empty", AppleConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.cfg.IsConfigured())
		})
	}
}

func TestSMTPConfig_IsConfigured(t *testing.T) {
	tests := []struct {
		name     string
		cfg      SMTPConfig
		expected bool
	}{
		{"all set", SMTPConfig{Host: "smtp.example.com", Username: "user", Password: "pass", FromAddress: "noreply@example.com"}, true},
		{"missing host", SMTPConfig{Username: "user", Password: "pass", FromAddress: "noreply@example.com"}, false},
		{"missing username", SMTPConfig{Host: "smtp.example.com", Password: "pass", FromAddress: "noreply@example.com"}, false},
		{"missing password", SMTPConfig{Host: "smtp.example.com", Username: "user", FromAddress: "noreply@example.com"}, false},
		{"missing from address", SMTPConfig{Host: "smtp.example.com", Username: "user", Password: "pass"}, false},
		{"all empty", SMTPConfig{}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.cfg.IsConfigured())
		})
	}
}

func TestLoad_BaseURLTrailingSlash(t *testing.T) {
	t.Setenv("APP_BASE_URL", "http://localhost:3000/")
	_, err := Load()
	assert.Error(t, err)
	assert.Contains(t, err.Error(), "APP_BASE_URL")
}

func TestAppConfig_SecureCookies(t *testing.T) {
	for env, want := range map[string]bool{"development": false, "test": false, "production": true, "staging": true, "": true} {
		assert.Equal(t, want, AppConfig{Env: env}.SecureCookies(), env)
	}
}

func TestAppConfig_ListenAddr_DefaultsToLoopback(t *testing.T) {
	cfg, err := Load()
	require.NoError(t, err)
	assert.Equal(t, "127.0.0.1:3000", cfg.App.ListenAddr())
	assert.Equal(t, "[::1]:80", AppConfig{Host: "::1", Port: 80}.ListenAddr())
}

// HERO-353: staging (and any non-dev env) gets the production checks.
func TestLoad_StagingRequiresEncryptionKey(t *testing.T) {
	for _, env := range []string{"staging"} {
		t.Setenv("APP_ENV", env)
		t.Setenv("ENCRYPTION_KEY", "change-me-32-byte-key-for-aes256")
		_, err := Load()
		require.Error(t, err, env)
		assert.Contains(t, err.Error(), "ENCRYPTION_KEY", env)
	}
}

// The second demo account signs in with no password: never on a real app.
func TestValidate_QAAccountsOnlyInAThrowawayApp(t *testing.T) {
	for env, ok := range map[string]bool{"development": true, "test": true, "staging": false, "production": false} {
		t.Setenv("APP_ENV", env)
		t.Setenv("APP_QA_ACCOUNTS", "true")
		_, err := Load()
		if ok {
			assert.NoError(t, err, env)
			continue
		}
		assert.ErrorContains(t, err, "APP_QA_ACCOUNTS", env)
	}
}
