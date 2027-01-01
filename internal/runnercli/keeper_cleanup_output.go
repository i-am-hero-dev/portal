package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
)

// nothingLeftIn: no process, request, output, stop or repo copy still needs the keeper.
// Whatever cannot be read counts as needed.
func nothingLeftIn(data, run string, rows []host.Record) bool {
	for i := range rows {
		r := rows[i].Recovery
		if len(rows[i].Pending) > 0 || r != nil && (len(r.Blockers) > 0 || r.Intervention != "") {
			return false
		}
	}
	held, err := (&Workspace{Reg: NewRegistry(data)}).heldBy(run)
	if err != nil || len(held) > 0 {
		return false
	}
	if _, err = os.Stat(stoppedPath(data, run)); !errors.Is(err, os.ErrNotExist) {
		return false
	}
	live, err := inspectKeeper(data, run)
	return !live && err == nil && allDelivered(data, run, rows)
}

// allDelivered: no journal of the run has output after the last committed event. Only
// output lines become events with a place in the journal, so only they can be committed.
func allDelivered(data, run string, rows []host.Record) bool {
	dirs, err := os.ReadDir(keeperBase(data, run))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	journals := map[int]string{}
	var at agent.Source
	committed := 0 // the attempt that holds the last committed event
	for _, d := range dirs {
		n, e := strconv.Atoi(d.Name())
		if e != nil || n < 1 || !d.IsDir() {
			continue
		}
		journals[n] = filepath.Join(keeperBase(data, run), d.Name())
		info, err := keeper.ReadInfo(journals[n])
		if err != nil {
			return false
		}
		// How the agents library names the keeper in an event's Source.
		id := fmt.Sprintf("%d-%d", info.KeeperPID, info.Started.UnixNano())
		for i := range rows {
			if c := rows[i].Spec.Committed; c != nil && c.Keeper == id && n >= committed {
				committed, at = n, *c
			}
		}
	}
	for n, dir := range journals {
		// A retry starts only after the output of the attempts before it is sent.
		if n < committed {
			continue
		}
		mark := agent.Source{}
		if n == committed {
			mark = at
		}
		if !deliveredUpTo(dir, mark) {
			return false
		}
	}
	return true
}

// deliveredUpTo: the journal in dir has no output past mark.
func deliveredUpTo(dir string, mark agent.Source) bool {
	records, err := keeper.ReadJournal(dir)
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	for i := range records {
		r := &records[i]
		if r.Kind == keeper.KindOut && (r.Seq > mark.Seq || r.Seq == mark.Seq && moreParts(r.Line, mark.Part)) {
			return false
		}
	}
	return true
}

// moreParts: the line holds more content blocks than the committed part covers, and
// each block can be an event of its own.
func moreParts(line string, part int) bool {
	var l struct {
		Message struct {
			Content json.RawMessage `json:"content"`
		} `json:"message"`
	}
	var blocks []json.RawMessage
	if json.Unmarshal([]byte(line), &l) != nil || json.Unmarshal(l.Message.Content, &blocks) != nil {
		return false
	}
	return len(blocks) > part+1
}
