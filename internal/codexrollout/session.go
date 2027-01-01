package codexrollout

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Files finds the rollouts of a session: its own thread and the subagent and
// reviewer threads it started, which name it in their first line. The first
// lines are read once per file. Not safe for concurrent use.
type Files struct {
	Dir string // ~/.codex/sessions

	meta map[string]meta // path → its first line
}

type meta struct {
	Thread  string
	Session string // the thread the person opened; Thread itself for that one
}

// file is one rollout of a session.
type file struct {
	path  string
	child bool
}

// bySession lists the rollouts per session, for the asked ones.
func (f *Files) bySession(want map[string]bool) (map[string][]file, error) {
	if f.meta == nil {
		f.meta = map[string]meta{}
	}
	out := map[string][]file{}
	err := filepath.WalkDir(f.Dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil // archived meanwhile, or Codex never ran here
			}
			return err
		}
		if !d.Type().IsRegular() || !strings.HasPrefix(d.Name(), "rollout-") || !strings.HasSuffix(d.Name(), ".jsonl") {
			return nil
		}
		m, ok := f.meta[path]
		if !ok {
			if m, ok = readMeta(path); !ok {
				return nil // its first line is not written yet: next time
			}
			f.meta[path] = m
		}
		if want[m.Session] {
			out[m.Session] = append(out[m.Session], file{path: path, child: m.Thread != m.Session})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("list codex rollouts: %w", err)
	}
	return out, nil
}

func readMeta(path string) (meta, bool) {
	fd, err := os.Open(path) //nolint:gosec // a file Codex wrote for this user
	if err != nil {
		return meta{}, false
	}
	defer fd.Close() //nolint:errcheck // read only
	raw, err := bufio.NewReader(fd).ReadBytes('\n')
	if err != nil {
		return meta{}, false
	}
	var l struct {
		Type    string `json:"type"`
		Payload struct {
			ID        string `json:"id"`
			SessionID string `json:"session_id"`
		} `json:"payload"`
	}
	if json.Unmarshal(raw, &l) != nil || l.Type != "session_meta" || l.Payload.ID == "" {
		return meta{}, true // not a rollout we know: do not read it again
	}
	m := meta{Thread: l.Payload.ID, Session: l.Payload.SessionID}
	if m.Session == "" {
		m.Session = m.Thread
	}
	return m, true
}

// Reader reads the usage of sessions that keep growing: each call reads only
// what was added to their files. Not safe for concurrent use.
type Reader struct {
	Files Files

	open map[string]map[string]*tail // session → path → what was read
}

type tail struct {
	child  bool
	offset int64
	usage  usage
}

// Read returns every request made so far by each of the sessions (thread
// ids), oldest first. A session without a request is not in the result. A
// session left out of ids is forgotten, and read from the start next time.
func (r *Reader) Read(ids []string) (map[string][]Entry, error) {
	want := make(map[string]bool, len(ids))
	for _, id := range ids {
		want[id] = true
	}
	found, err := r.Files.bySession(want)
	if err != nil {
		return nil, err
	}
	open := make(map[string]map[string]*tail, len(found))
	out := make(map[string][]Entry, len(found))
	for id, files := range found {
		open[id] = map[string]*tail{}
		for _, f := range files {
			t := r.open[id][f.path]
			if t == nil {
				t = &tail{child: f.child}
			}
			if err = t.read(f.path); err != nil {
				return nil, err
			}
			open[id][f.path] = t
		}
		if all := merge(files, open[id]); len(all) > 0 {
			out[id] = all
		}
	}
	r.open = open
	return out, nil
}

// merge puts the requests of a session's files together, oldest first. A
// response id counts once for the whole session, whichever files hold it; the
// session's own thread comes first, so a request it shares with a subagent's
// file stays its own.
func merge(files []file, tails map[string]*tail) []Entry {
	var out []Entry
	seen := map[string]bool{}
	for _, child := range []bool{false, true} {
		for _, f := range files {
			if f.child != child {
				continue
			}
			for _, e := range tails[f.path].usage.entries() {
				if e.id != "" && seen[e.id] {
					continue
				}
				seen[e.id] = true
				e.id, e.Sidechain = "", child
				out = append(out, e)
			}
		}
	}
	// The times are RFC 3339 in UTC with a fixed length: text order is time
	// order.
	slices.SortStableFunc(out, func(a, b Entry) int { return strings.Compare(a.At, b.At) })
	return out
}

// read takes the complete lines added since the last call. A last line still
// being written is left for the next one.
func (t *tail) read(path string) error {
	fd, err := os.Open(path) //nolint:gosec // a file Codex wrote for this user
	if errors.Is(err, fs.ErrNotExist) {
		return nil // archived meanwhile: what was read stays
	}
	if err != nil {
		return fmt.Errorf("open codex rollout: %w", err)
	}
	defer fd.Close() //nolint:errcheck // read only
	st, err := fd.Stat()
	if err != nil {
		return fmt.Errorf("read codex rollout: %w", err)
	}
	if st.Size() < t.offset { // written anew
		*t = tail{child: t.child}
	}
	if st.Size() == t.offset {
		return nil
	}
	if _, err = fd.Seek(t.offset, io.SeekStart); err != nil {
		return fmt.Errorf("read codex rollout: %w", err)
	}
	in := bufio.NewReaderSize(fd, 1<<20)
	for {
		raw, rerr := in.ReadBytes('\n')
		if errors.Is(rerr, io.EOF) {
			return nil
		}
		if rerr != nil {
			return fmt.Errorf("read codex rollout: %w", rerr)
		}
		t.offset += int64(len(raw))
		t.usage.add(raw)
	}
}
