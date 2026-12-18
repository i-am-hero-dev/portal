package runnercli

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"

	"iamhero.dev/pkg/safehttp"
)

func TestCheckMCPURL_PublicHostsOnly(t *testing.T) {
	old := lookupIP
	t.Cleanup(func() { lookupIP = old })
	lookupIP = func(_ context.Context, host string) ([]net.IPAddr, error) {
		if host == "rebind.example.com" {
			return []net.IPAddr{{IP: net.ParseIP("10.0.0.5")}}, nil
		}
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	for _, bad := range []string{
		"http://mcp.example.com", "https://u:p@mcp.example.com", "https://localhost/mcp", "https://127.0.0.1/mcp",
		"https://[::1]/mcp", "https://169.254.169.254/latest", "https://192.168.64.1:55013", "https://10.1.2.3",
		"https://100.100.1.1", "https://router.local", "https://rebind.example.com/mcp",
	} {
		require.Error(t, checkMCPURL(bad), bad)
	}
	require.NoError(t, checkMCPURL("https://mcp.context7.com/mcp"))
}

// The runner's MCP check is the product's one URL rule: every URL that the
// webhook check refuses is refused here too (and the accepted ones pass).
func TestCheckMCPURL_RefusesWhatSafehttpRefuses(t *testing.T) {
	old := lookupIP
	t.Cleanup(func() { lookupIP = old })
	lookupIP = func(context.Context, string) ([]net.IPAddr, error) {
		return []net.IPAddr{{IP: net.ParseIP("93.184.216.34")}}, nil
	}
	for _, u := range safehttp.RefusedURLs() {
		require.Error(t, checkMCPURL(u), u)
	}
	for _, u := range safehttp.AcceptedURLs() {
		require.NoError(t, checkMCPURL(u), u)
	}
}
