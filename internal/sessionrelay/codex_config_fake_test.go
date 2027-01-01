package sessionrelay

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
)

// fakeConfig is the MCP part of the daemon's config. The log has every change and
// reload in order.
type fakeConfig struct {
	mu       sync.Mutex
	servers  map[string]map[string]any
	layer    string // where the servers come from; "" is the user's file
	file     string // the file Codex names as their origin
	version  int
	log      []string
	onReload func(c *fakeConfig) // the user edits the file, the runner stops
	// beforeWrite runs before a write is checked (the user saves the file first);
	// afterWrite after it was done (its answer is lost).
	beforeWrite, afterWrite func(c *fakeConfig)
}

const headersKey = "env_http_headers"

func (c *fakeConfig) answer(method string, p map[string]any) (result any, refused string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	switch method {
	case "config/read":
		layer := c.layer
		if layer == "" {
			layer = "user"
		}
		origins := map[string]any{}
		for name := range c.servers {
			origins["mcp_servers."+name+".url"] = map[string]any{"name": map[string]string{"type": layer, "file": c.file}, "version": strconv.Itoa(c.version)}
		}
		b, _ := json.Marshal(c.servers)
		return map[string]any{"config": map[string]any{"mcp_servers": json.RawMessage(b)}, "origins": origins}, ""
	case "config/batchWrite":
		if f := c.beforeWrite; f != nil {
			c.beforeWrite = nil
			f(c)
		}
		if p["expectedVersion"] != strconv.Itoa(c.version) {
			return nil, "modified since last read"
		}
		c.version++
		for _, e := range p["edits"].([]any) {
			edit := e.(map[string]any)
			path := edit["keyPath"].(string)
			b, _ := json.Marshal(edit["value"])
			c.log = append(c.log, path+"="+string(b))
			parts := strings.Split(path, ".") // mcp_servers, name, table[, key]
			server := c.servers[parts[1]]
			switch {
			case len(parts) == 4 && edit["value"] == nil:
				delete(server[parts[2]].(map[string]any), parts[3])
			case len(parts) == 4:
				server[parts[2]].(map[string]any)[parts[3]] = edit["value"]
			case edit["value"] == nil:
				delete(server, parts[2])
			default:
				server[parts[2]] = edit["value"]
			}
		}
		if f := c.afterWrite; f != nil {
			c.afterWrite = nil
			f(c)
		}
	case "config/mcpServer/reload":
		c.log = append(c.log, "reload")
		if c.onReload != nil {
			c.onReload(c)
		}
	}
	return map[string]any{"version": strconv.Itoa(c.version)}, ""
}

// steps are the log since the last call.
func (c *fakeConfig) steps() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	l := c.log
	c.log = nil
	return l
}

func (c *fakeConfig) headers() any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.servers["iamhero"][headersKey]
}

// httpHeaders is the other table, the one the relay makes first.
func (c *fakeConfig) httpHeaders() any {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.servers["iamhero"][httpHeadersKey]
}

// noHub is a hub that is away.
type noHub struct{}

func (noHub) RoundTrip(*http.Request) (*http.Response, error) { return nil, errors.New("no hub") }
