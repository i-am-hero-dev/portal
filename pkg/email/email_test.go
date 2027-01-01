package email

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		addr    string
		wantErr bool
	}{
		{"valid simple", "user@example.com", false},
		{"valid with subdomain", "user@mail.example.com", false},
		{"valid with plus", "user+tag@example.com", false},
		{"valid with dots", "first.last@example.com", false},
		{"empty", "", true},
		{"no at sign", "userexample.com", true},
		{"no domain", "user@", true},
		{"no local part", "@example.com", true},
		{"no dot in domain", "user@localhost", true},
		{"CRLF injection in local", "user\r\n@example.com", true},
		{"CRLF injection in domain", "user@example\r\n.com", true},
		{"newline injection", "user\n@example.com", true},
		{"carriage return injection", "user\r@example.com", true},
		{"bare newline in middle", "us\ner@example.com", true},
		{"spaces only", "   ", true},
		{"double at", "user@@example.com", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := Validate(tt.addr)
			if tt.wantErr {
				assert.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestNormalize(t *testing.T) {
	assert.Equal(t, "user@example.com", Normalize("  User@Example.COM  "))
	assert.Equal(t, "test@test.com", Normalize("test@test.com"))
	assert.Equal(t, "", Normalize("  "))
}
