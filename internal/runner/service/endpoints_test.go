package service

import (
	"testing"

	"github.com/stretchr/testify/require"
)

func TestCheckBaseURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://gateway.example.com/": "https://gateway.example.com",
		"https://x.example/proxy":      "https://x.example/proxy",
		"http://localhost:8080":        "http://localhost:8080",
	} {
		got, err := CheckBaseURL(in, false)
		require.NoError(t, err, in)
		require.Equal(t, want, got)
	}
	for _, bad := range []string{"http://gateway.example.com", "https://169.254.169.254/v1", "http://169.254.169.254", "https://[fe80::1]", "https://0.0.0.0", "https://192.168.64.1:8443", "https://[::ffff:192.168.64.1]:8443", "https://[::ffff:c0a8:4001]", "https://metadata.google.internal", "https://METADATA.google.internal.", "https://u:p@x.example", "https://x.example/?k=v", "gateway", "", `https://x.example/a" -A b`, "https://x.example/a b", `https://x.example/a\\b`} {
		_, err := CheckBaseURL(bad, false)
		require.Error(t, err, bad)
	}
}

func TestCheckBaseURL_ProductionRefusesCleartextLocalhost(t *testing.T) {
	for _, in := range []string{"http://localhost:8080", "http://127.0.0.1:8080"} {
		_, err := CheckBaseURL(in, true)
		require.Error(t, err, in)
	}
	got, err := CheckBaseURL("https://gateway.example.com", true)
	require.NoError(t, err)
	require.Equal(t, "https://gateway.example.com", got)
}
