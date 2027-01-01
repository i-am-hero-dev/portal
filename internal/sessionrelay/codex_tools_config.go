package sessionrelay

import (
	"context"
	"errors"
	"strings"
)

// The two header tables of a server that the relay may make for a moment. It only
// ever makes a table the user does not have, and never writes into one of the
// user's: so how the user wrote theirs does not matter, and a table that holds
// nothing but our entry was made by a runner. http_headers comes first: it is
// rarely used, and the header it sends goes to our own hub. env_http_headers sends
// none, for the variable it names is set nowhere.
const (
	httpHeadersKey = "http_headers"
	envHeadersKey  = "env_http_headers"
)

// mcpServers are the servers of the Codex config that point at the hub.
type mcpServers struct {
	free    []freeServer // servers with a header table the relay may make
	marked  []string     // what to remove, as key paths: our table, or our entry in a table
	taken   []string     // servers that are left alone: both tables are the user's, or not in their file
	version string       // of the user's config file
}

// freeServer is a server the relay may change for a moment.
type freeServer struct {
	name string
	path string // the key path of the table that the user does not have
}

// iamheroServers reads them. An entry is ours when it has this value; with "",
// when a runner made it.
func iamheroServers(ctx context.Context, c *codexConn, address, value string) (s mcpServers, err error) {
	var r struct {
		Config struct {
			Servers map[string]struct {
				URL  string            `json:"url"`
				HTTP map[string]string `json:"http_headers"`
				Env  map[string]string `json:"env_http_headers"`
			} `json:"mcp_servers"`
		} `json:"config"`
		Origins map[string]struct {
			Name struct {
				Type string `json:"type"`
			} `json:"name"`
			Version string `json:"version"`
		} `json:"origins"`
	}
	if err = c.Call(ctx, "config/read", map[string]any{}, &r); err != nil {
		return s, err
	}
	for name, server := range r.Config.Servers {
		if strings.TrimRight(server.URL, "/") != address {
			continue
		}
		from := r.Origins["mcp_servers."+name+".url"]
		if from.Name.Type != "user" || !serverName.MatchString(name) {
			s.taken = append(s.taken, name)
			continue
		}
		s.version = from.Version
		prefix := "mcp_servers." + name + "."
		found := false
		for key, table := range map[string]map[string]string{httpHeadersKey: server.HTTP, envHeadersKey: server.Env} {
			now := table[toolsMark]
			if !madeByRunner.MatchString(now) || value != "" && now != value {
				continue
			}
			found = true
			path := prefix + key
			if len(table) > 1 { // the user added to it meanwhile: only our entry goes
				path += "." + toolsMark
			}
			s.marked = append(s.marked, path)
		}
		switch {
		case found:
		case server.HTTP == nil:
			s.free = append(s.free, freeServer{name: name, path: prefix + httpHeadersKey})
		case server.Env == nil:
			s.free = append(s.free, freeServer{name: name, path: prefix + envHeadersKey})
		default:
			s.taken = append(s.taken, name)
		}
	}
	return s, nil
}

// errEntryGone: the file changed after our write and our entry is not in it any
// more, so the reload may have read the file without it. The build is tried again.
var errEntryGone = errors.New("our entry was written over before it was taken back")

// allMarked tells whether every table we made still holds our entry: the table
// itself, or our key in it once the user added keys of their own.
func allMarked(paths, marked []string) bool {
	for _, p := range paths {
		found := false
		for _, m := range marked {
			if m == p || strings.HasPrefix(m, p+".") {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// headerEdit is one write: value nil removes the key path.
type headerEdit struct {
	path  string
	value any
}

// removals are edits that remove these key paths.
func removals(paths []string) []headerEdit {
	edits := make([]headerEdit, 0, len(paths))
	for _, p := range paths {
		edits = append(edits, headerEdit{path: p})
	}
	return edits
}
