package sessionrelay

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// A Codex thread reads the tools of an MCP server once and ignores the news that
// they changed. It connects again when the settings of the server are different
// at a reload. So after a deploy of the hub the relay changes one setting of the
// iamhero server in the user's Codex config, asks for a reload and takes the
// change back at once: the open threads read the tools again, at the latest in
// their next turn, and the config is as it was.

const (
	// toolsLookEvery is how often the relay asks the hub for its build. A build
	// counts when two looks in a row name it: during a deploy two hubs answer.
	toolsLookEvery = time.Minute
	// toolsPauseMax is the longest pause between tries that fail.
	toolsPauseMax = time.Hour
	// toolsMark is the header of the setting, toolsVar and the build its value. In
	// http_headers it is sent to the hub, which ignores it; in env_http_headers it
	// names an environment variable nobody sets, so nothing is sent.
	toolsMark = "X-Iamhero-Tools"
	toolsVar  = "IAMHERO_TOOLS_"
	// takeBackLimit bounds taking the setting back, also when the runner stops.
	takeBackLimit = 10 * time.Second
)

// codexTools is what the relay knows of the hub's build. One look runs at a time,
// beside the loop, so a slow Codex holds up no message. While busy is set, the
// other fields belong to the look.
type codexTools struct {
	busy  atomic.Bool
	looks sync.WaitGroup // the relay waits for it before it stops
	next  time.Time      // the next look
	seen  string         // the build of the last look
	fails int            // tries in a row that failed
	// done names the servers whose threads read the tools of a build. The build
	// is written down only when every server is in it: a server that is left
	// alone now may be free at a later look of the same build.
	done map[string]string
	told string // the build for which the servers left alone were logged
}

// serverName is a name that can stand in a key path as it is.
var serverName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

var (
	commitID = regexp.MustCompile(`^[0-9a-f]{4,40}$`)
	// madeByRunner is a value only a runner writes. The name of the header alone
	// does not make an entry ours: the user may have one of the same name.
	madeByRunner = regexp.MustCompile("^" + toolsVar + `[0-9a-f]{4,40}$`)
)

// readToolsAgain starts a look when one is due and Codex runs.
func (l *CodexLink) readToolsAgain(ctx context.Context, r *Relay, now time.Time) {
	if l.conn == nil || l.open.silent || l.tools.busy.Load() || now.Before(l.tools.next) {
		return
	}
	l.tools.busy.Store(true)
	l.tools.looks.Go(func() {
		defer l.tools.busy.Store(false)
		pause := toolsLookEvery
		if err := l.lookAtTools(ctx, r); err != nil {
			pause = min(toolsLookEvery<<min(l.tools.fails, 10), toolsPauseMax)
			l.tools.fails++
			r.Logf("session relay: open Codex threads may keep the tools of an earlier hub, next try in %s: %v", pause, err)
		} else {
			l.tools.fails = 0
		}
		l.tools.next = now.Add(pause)
	})
}

// lookAtTools makes the open threads read the tools when the hub has a new build.
// The build is written down only when everything went well.
func (l *CodexLink) lookAtTools(ctx context.Context, r *Relay) error {
	c, err := dialCodex(ctx, l.Sock)
	if err != nil {
		return err
	}
	defer c.Close()
	address := r.Hub.BaseURL + "/mcp"
	s, err := iamheroServers(ctx, c, address, "")
	if err != nil {
		return err
	}
	if len(s.marked) > 0 { // left behind by a runner that was killed
		return l.takeBack(ctx, c, address, "", nil, "")
	}
	build, err := r.Hub.Build(ctx)
	if err != nil {
		return err
	}
	settled := build == l.tools.seen
	l.tools.seen = build
	r.mu.Lock()
	known := r.state.CodexTools
	r.mu.Unlock()
	if !settled || !commitID.MatchString(build) || build == known {
		return nil
	}
	// Only a reload of this build counts: a server done for another one, or whose
	// reload of this one failed, may have threads with other tools.
	maps.DeleteFunc(l.tools.done, func(_, v string) bool { return v != build })
	var due mcpServers
	due.version = s.version
	for _, f := range s.free {
		if l.tools.done[f.name] != build {
			due.free = append(due.free, f)
		}
	}
	if len(due.free) > 0 {
		// From the first write on some threads may have the new tools while others
		// do not: no build is on record until all are done, so a rollback to the
		// one on record is not taken for done already.
		if known != "" {
			r.mu.Lock()
			r.state.CodexTools = ""
			r.saveStateLocked()
			r.mu.Unlock()
		}
		if err = l.reload(ctx, c, address, due, build); err != nil {
			return err
		}
		if l.tools.done == nil {
			l.tools.done = map[string]string{}
		}
		for _, f := range due.free {
			l.tools.done[f.name] = build
		}
		r.Logf("session relay: open Codex threads read the tools of hub build %s", build)
	}
	if len(s.taken) > 0 {
		if l.tools.told != build {
			l.tools.told = build
			r.Logf("session relay: open Codex threads keep their tools: MCP server %s has settings that cannot be changed and taken back as they were, or is not in the user's config", strings.Join(s.taken, ", "))
		}
		return nil // looked at again next time: the user may change it
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.state.CodexTools = build
	r.saveStateLocked()
	return nil
}

// reload changes the setting, reloads and takes the change back, whatever
// happened before it.
func (l *CodexLink) reload(ctx context.Context, c *codexConn, address string, s mcpServers, build string) error {
	value := toolsVar + build
	edits := make([]headerEdit, 0, len(s.free))
	paths := make([]string, 0, len(s.free))
	for _, f := range s.free {
		e := headerEdit{path: f.path, value: map[string]string{toolsMark: value}}
		edits = append(edits, e)
		paths = append(paths, e.path)
	}
	version, err := writeHeaders(ctx, c, edits, s.version)
	var refused *rpcError
	if errors.As(err, &refused) {
		return err // nothing was written
	}
	if err == nil {
		err = c.Call(ctx, "config/mcpServer/reload", map[string]any{}, nil)
	}
	return errors.Join(err, l.takeBack(ctx, c, address, value, paths, version))
}

// takeBack removes the setting, also when the runner is stopping. A connection
// that broke is replaced by a new one.
func (l *CodexLink) takeBack(ctx context.Context, c *codexConn, address, value string, paths []string, version string) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), takeBackLimit)
	defer cancel()
	first, stop := context.WithTimeout(ctx, takeBackLimit/2) // leaves time for the new connection
	defer stop()
	err := unmark(first, c, address, value, paths, version)
	var refused *rpcError
	if err != nil && !errors.As(err, &refused) {
		var fresh *codexConn
		if fresh, err = dialCodex(ctx, l.Sock); err == nil {
			defer fresh.Close()
			err = unmark(ctx, fresh, address, value, paths, version)
		}
	}
	if err != nil {
		return fmt.Errorf("take the setting back: %w", err)
	}
	return nil
}

// unmark removes the setting from the file we wrote, known by its version. When
// that is not known, or somebody changed the file since, it looks what is there
// now, and entries of the user's stay.
func unmark(ctx context.Context, c *codexConn, address, value string, paths []string, version string) error {
	overwritten := false
	if version != "" {
		_, err := writeHeaders(ctx, c, removals(paths), version)
		var refused *rpcError
		if !errors.As(err, &refused) {
			return err
		}
		overwritten = true
	}
	s, err := iamheroServers(ctx, c, address, value)
	if err != nil {
		return err
	}
	// Somebody wrote the file after us: each server whose entry is gone may have
	// reloaded without it, so the build is tried again even when others are found.
	gone := overwritten && !allMarked(paths, s.marked)
	if len(s.marked) > 0 {
		if _, err = writeHeaders(ctx, c, removals(s.marked), s.version); err != nil {
			return err
		}
	}
	if gone {
		return errEntryGone
	}
	return nil
}

// writeHeaders makes these edits in one write. It is refused when the file is not
// of this version any more, and returns the version of the new file.
func writeHeaders(ctx context.Context, c *codexConn, edits []headerEdit, version string) (string, error) {
	out := make([]map[string]any, 0, len(edits))
	for _, e := range edits {
		out = append(out, map[string]any{"keyPath": e.path, "value": e.value, "mergeStrategy": "replace"})
	}
	var res struct {
		Version string `json:"version"`
	}
	err := c.Call(ctx, "config/batchWrite", map[string]any{"edits": out, "expectedVersion": version}, &res)
	return res.Version, err
}
