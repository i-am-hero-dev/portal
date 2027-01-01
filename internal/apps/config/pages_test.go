package config

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPagesConfig_Validate(t *testing.T) {
	prod := AppConfig{Env: "production", BaseURL: "https://iamhero.dev"}
	dev := AppConfig{Env: "development", BaseURL: "http://localhost:3000"}
	tests := []struct {
		name string
		url  string
		app  AppConfig
		ok   bool
	}{
		{"off", "", prod, true},
		{"production https", "https://iamhero.page", prod, true},
		{"dev localhost", "http://pages.localhost:3000", dev, true},
		{"http in production", "http://iamhero.page", prod, false},
		{"same host as the hub", "https://iamhero.dev", prod, false},
		{"same host, other port", "http://localhost:3001", dev, false},
		{"trailing slash", "https://iamhero.page/", prod, false},
		{"path", "https://iamhero.page/x", prod, false},
		{"no scheme", "iamhero.page", prod, false},
		{"subdomain of the hub", "https://pages.iamhero.dev", prod, false},
		{"parent of the hub", "https://dev", prod, false},
		{"hub is a subdomain of pages", "https://iamhero.dev", AppConfig{Env: "production", BaseURL: "https://app.iamhero.dev"}, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := PagesConfig{BaseURL: tt.url}.validate(tt.app)
			if tt.ok {
				require.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestPagesConfig_Host(t *testing.T) {
	assert.Equal(t, "iamhero.page", PagesConfig{BaseURL: "https://IAMHERO.page"}.Host())
	assert.Equal(t, "pages.localhost", PagesConfig{BaseURL: "http://pages.localhost:3000"}.Host())
	assert.False(t, PagesConfig{}.Enabled())
}

// The abuse address ends up in a mailto: link on public pages: one plain
// address or nothing.
func TestPagesConfig_AbuseContact(t *testing.T) {
	app := AppConfig{Env: "production", BaseURL: "https://iamhero.dev"}
	for contact, ok := range map[string]bool{
		"":                                true,
		"abuse@example.com":               true,
		"a.b+c@mail.example.org":          true,
		"abuse@example.com?subject=x":     false,
		"abuse@example.com, me@evil.test": false,
		"two words@example.com":           false,
		"javascript:alert(1)":             false,
		"abuse@localhost":                 false,
	} {
		err := PagesConfig{BaseURL: "https://iamhero.page", AbuseContact: contact}.validate(app)
		if ok {
			require.NoError(t, err, contact)
		} else {
			require.Error(t, err, contact)
		}
	}
}

func TestPagesConfig_ValidatePublic(t *testing.T) {
	prod := AppConfig{Env: "production", BaseURL: "https://iamhero.dev"}
	tests := []struct {
		name          string
		pages, public string
		ok            bool
	}{
		{"off", "https://iamhero.page", "", true},
		{"its own domain", "https://iamhero.page", "https://iamhero.link", true},
		{"without the pages site", "", "https://iamhero.link", false},
		{"same as the pages site", "https://iamhero.page", "https://iamhero.page", false},
		{"same as the hub", "https://iamhero.page", "https://iamhero.dev", false},
		{"subdomain of the pages site", "https://iamhero.page", "https://p.iamhero.page", false},
		{"subdomain of the hub", "https://iamhero.page", "https://p.iamhero.dev", false},
		{"http in production", "https://iamhero.page", "http://iamhero.link", false},
		{"trailing slash", "https://iamhero.page", "https://iamhero.link/", false},
		{"path", "https://iamhero.page", "https://iamhero.link/x", false},
		{"user info", "https://iamhero.page", "https://iamhero.link@evil.example", false},
		{"fragment", "https://iamhero.page", "https://iamhero.link#x", false},
		{"port in production", "https://iamhero.page", "https://iamhero.link:8443", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := PagesConfig{BaseURL: tt.pages, PublicBaseURL: tt.public}.validate(prod)
			if tt.ok {
				require.NoError(t, err)
			} else {
				assert.Error(t, err)
			}
		})
	}
}

func TestPagesConfig_PublicOrigin(t *testing.T) {
	c := PagesConfig{BaseURL: "https://iamhero.page"}
	assert.Equal(t, "https://iamhero.page", c.PublicOrigin(), "no public site: the pages site")
	assert.Equal(t, "", c.PublicHost())
	c.PublicBaseURL = "https://IAMHERO.link"
	assert.Equal(t, "https://IAMHERO.link", c.PublicOrigin())
	assert.Equal(t, "iamhero.link", c.PublicHost())
}
