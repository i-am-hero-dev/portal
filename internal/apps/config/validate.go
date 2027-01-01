package config

import (
	"fmt"
	"net/url"
	"strings"
)

func (c *Config) validate() error {
	// Validate APP_ENV against known values — a typo like "productioon"
	// would silently bypass all production security checks.
	validEnvs := map[string]bool{"development": true, "staging": true, "production": true, "test": true}
	if !validEnvs[c.App.Env] {
		return fmt.Errorf("APP_ENV must be one of development|staging|production|test, got %q", c.App.Env)
	}

	if c.App.Port < 1 || c.App.Port > 65535 {
		return fmt.Errorf("APP_PORT must be between 1 and 65535, got %d", c.App.Port)
	}

	// APP_BASE_URL must be a valid URL without trailing slash.
	if strings.HasSuffix(c.App.BaseURL, "/") {
		return fmt.Errorf("APP_BASE_URL must not have a trailing slash, got %q", c.App.BaseURL)
	}
	if _, err := url.ParseRequestURI(c.App.BaseURL); err != nil {
		return fmt.Errorf("APP_BASE_URL is not a valid URL: %w", err)
	}

	if err := c.Limits.validate(); err != nil {
		return err
	}
	if err := c.Push.validate(); err != nil {
		return err
	}
	if err := c.Pages.validate(c.App); err != nil {
		return err
	}

	if c.LLM.Provider != "" {
		validProviders := map[string]bool{"anthropic": true, "openai": true}
		if !validProviders[c.LLM.Provider] {
			return fmt.Errorf("LLM_PROVIDER must be one of anthropic|openai, got %q", c.LLM.Provider)
		}
	}

	// Every environment except development/test is held to production's
	// rules, so staging or a misspelt APP_ENV cannot run on placeholder keys.
	if !c.App.IsDevOrTest() {
		if c.App.QAAccounts {
			return fmt.Errorf("APP_QA_ACCOUNTS is only for a throwaway app: it must be off when APP_ENV is %s", c.App.Env)
		}
		if len(c.Encrypt.Key) != 32 {
			return fmt.Errorf("ENCRYPTION_KEY must be exactly 32 bytes for AES-256 in production, got %d", len(c.Encrypt.Key))
		}
		if c.Encrypt.Key == "change-me-32-byte-key-for-aes256" {
			return fmt.Errorf("ENCRYPTION_KEY must not use the default placeholder value in production")
		}
		if _, err := c.Encrypt.Keyring(); err != nil {
			return err
		}
		if c.Mongo.URI == "mongodb://localhost:27117" {
			return fmt.Errorf("MONGO_URI must not use default localhost in production")
		}
		if c.Redis.URI == "redis://localhost:6389" {
			return fmt.Errorf("REDIS_URI must not use default localhost in production")
		}
	}

	return nil
}
