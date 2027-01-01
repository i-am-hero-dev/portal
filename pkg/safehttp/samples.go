package safehttp

// RefusedURLs lists URLs the one public-https rule must refuse: every host
// spelling and every address range it knows. Each caller that checks a
// user-supplied URL (webhooks, @prod checks, the runner's MCP hosts) runs all
// of them through its own entry point in a table test, so the callers cannot
// drift apart again.
func RefusedURLs() []string {
	return []string{
		"http://hooks.example.com/x", "https://user:pw@hooks.example.com/x", "ftp://x", "not a url", "https:///nohost",
		// names that are local by spelling
		"https://localhost/x", "https://LOCALHOST/x", "https://localhost./x", "https://app.localhost/x", "https://printer.local/x",
		"https://metadata.google.internal/computeMetadata/v1/", "https://db.internal/x", "https://Metadata.Internal./x",
		// loopback, private, link-local, multicast, unspecified
		"https://127.0.0.1/x", "https://[::1]/x", "https://10.0.0.5/x", "https://172.16.0.1/x",
		"https://169.254.169.254/latest/meta-data", "https://[fe80::1]/x", "https://224.0.0.1/x", "https://0.0.0.0/x", "https://[::]/x",
		// ranges net.IP does not call private
		"https://100.64.0.1/x", "https://100.100.100.200/x", "https://0.1.2.3/x", "https://192.0.0.8/x", "https://198.18.0.1/x",
		"https://198.19.255.255/x", "https://240.0.0.1/x", "https://255.255.255.254/x",
		"https://[64:ff9b::a00:1]/x", "https://[2002:a00:1::]/x", "https://[::ffff:10.0.0.1]/x", "https://[::ffff:100.64.0.1]/x",
	}
}

// AcceptedURLs lists URLs of public hosts the rule must let through when the
// host name resolves to a public address.
func AcceptedURLs() []string {
	return []string{"https://hooks.example.com/x", "https://mcp.context7.com/mcp", "https://8.8.8.8/hook", "https://[2606:4700::1111]/x"}
}
