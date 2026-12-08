package runnercli

import (
	"context"
	"net"
	"testing"

	"github.com/stretchr/testify/require"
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
