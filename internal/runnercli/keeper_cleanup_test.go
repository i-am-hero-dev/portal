package runnercli

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/i-am-hero-dev/agents/agent"
	"github.com/stretchr/testify/require"

	"iamhero.dev/internal/runner/model"
)

func TestKeeperCleanup_AnEndedKeeperLeaves(t *testing.T) {
	for name, prepare := range map[string]func(*leftDesk){
		"folder and row": func(*leftDesk) {},
		"row only":       func(d *leftDesk) { require.NoError(d.t, os.RemoveAll(keeperBase(d.data, d.run))) },
		"folder only": func(d *leftDesk) {
			require.NoError(d.t, d.reg.Delete(d.row.Spec.ID))
			require.NoError(d.t, os.RemoveAll(filepath.Join(keeperBase(d.data, d.run), "1")))
			d.write("thread", "t")
		},
		"codex": func(d *leftDesk) {
			require.NoError(d.t, os.RemoveAll(filepath.Join(keeperBase(d.data, d.run), "1")))
			d.row.Spec.Options["pipeline"] = model.CodexPipeline
			d.row.Spec.Options["daemon"] = "instance-1" // no socket: that daemon is gone
			d.row.Recovery = &agent.Recovery{Active: true, InFlight: &agent.ToolCall{ID: "1"}}
			d.save()
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newLeftDesk(t)
			prepare(d)
			d.clean(http.StatusOK, d.run)
			d.gone()
			d.clean(http.StatusOK, d.run)
			d.gone()
		})
	}
}

func TestKeeperCleanup_NoAnswerKeepsAll(t *testing.T) {
	for name, status := range map[string]int{"older hub": http.StatusNotFound, "hub down": http.StatusBadGateway, "not ended": http.StatusOK} {
		t.Run(name, func(t *testing.T) {
			d := newLeftDesk(t)
			d.clean(status)
			folder, row := d.left()
			require.True(t, folder && row)
		})
	}
}

func TestKeeperCleanup_WhatIsStillNeededStays(t *testing.T) {
	for name, c := range map[string]struct{ need, clear func(*leftDesk) }{
		"live process": {
			func(d *leftDesk) {
				require.NoError(d.t, os.Remove(filepath.Join(keeperBase(d.data, d.run), "1", "exit.json")))
				d.write("2/keeper.json", `{"version":1,"keeper_pid":1}`)
			},
			func(d *leftDesk) {
				require.NoError(d.t, os.RemoveAll(filepath.Join(keeperBase(d.data, d.run), "2")))
				d.write("1/exit.json", `{"code":0}`)
			},
		},
		"unreadable keeper": {
			func(d *leftDesk) { d.write("2/keeper.json", "{") },
			func(d *leftDesk) {
				require.NoError(d.t, os.RemoveAll(filepath.Join(keeperBase(d.data, d.run), "2")))
			},
		},
		"output not committed": {
			func(d *leftDesk) { d.row.Spec.Committed.Seq = 0; d.save() },
			func(d *leftDesk) { d.row.Spec.Committed.Seq = 1; d.save() },
		},
		"committed by another keeper": {
			func(d *leftDesk) { d.row.Spec.Committed.Keeper = "1-1"; d.save() },
			func(d *leftDesk) {
				require.NoError(d.t, os.Remove(filepath.Join(keeperBase(d.data, d.run), "1", "journal.jsonl")))
			},
		},
		"half a line committed": {
			func(d *leftDesk) {
				d.write("1/journal.jsonl", `{"seq":1,"kind":"out","line":"{\"message\":{\"content\":[{},{}]}}"}`+"\n")
			},
			func(d *leftDesk) { d.row.Spec.Committed.Part = 1; d.save() },
		},
		"pending approval": {
			func(d *leftDesk) { d.row.Pending = []agent.Approval{{ID: "1"}}; d.save() },
			func(d *leftDesk) { d.row.Pending = nil; d.save() },
		},
		"blocker": {
			func(d *leftDesk) { d.row.Recovery = &agent.Recovery{Blockers: []agent.Approval{{ID: "1"}}}; d.save() },
			func(d *leftDesk) { d.row.Recovery = &agent.Recovery{}; d.save() },
		},
		"intervention": {
			func(d *leftDesk) { d.row.Recovery = &agent.Recovery{Intervention: "look"}; d.save() },
			func(d *leftDesk) { d.row.Recovery = nil; d.save() },
		},
		"stopped session not cleaned yet": {
			func(d *leftDesk) { d.write("stopped.json", "{}") },
			func(d *leftDesk) { require.NoError(d.t, os.Remove(stoppedPath(d.data, d.run))) },
		},
		"held repo copy": {
			func(d *leftDesk) {
				require.NoError(d.t, NewRegistry(d.data).Put(&Folder{Path: filepath.Join(d.data, "copy"), Kind: KindClone, LiveRun: d.run}))
			},
			func(d *leftDesk) {
				require.NoError(d.t, NewRegistry(d.data).Put(&Folder{Path: filepath.Join(d.data, "copy"), Kind: KindClone}))
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			d := newLeftDesk(t)
			c.need(d)
			d.clean(http.StatusOK, d.run)
			folder, row := d.left()
			require.True(t, folder && row)
			c.clear(d)
			d.clean(http.StatusOK, d.run)
			d.gone()
		})
	}
}

func TestKeeperCleanup_AHalfRemovalIsFinished(t *testing.T) {
	d := newLeftDesk(t)
	keepers := filepath.Join(d.data, "keepers")
	require.NoError(t, os.Chmod(keepers, 0o500))
	t.Cleanup(func() { _ = os.Chmod(keepers, 0o700) }) //nolint:errcheck // the folder is temporary
	d.clean(http.StatusOK, d.run)
	folder, row := d.left()
	require.True(t, folder && row, "the row is the evidence while the folder cannot go")

	// The runner stopped after the folder was taken away and before the row went.
	require.NoError(t, os.Chmod(keepers, 0o700))
	require.NoError(t, os.Rename(keeperBase(d.data, d.run), filepath.Join(keepers, droppedPrefix+d.run)))
	d.clean(http.StatusOK, d.run)
	d.gone()
	_, err := os.Stat(filepath.Join(keepers, droppedPrefix+d.run))
	require.ErrorIs(t, err, os.ErrNotExist)
}

func TestKeeperCleanup_UnreadableRowKeepsFoldersWithoutOne(t *testing.T) {
	d := newLeftDesk(t)
	require.NoError(t, d.reg.Delete(d.row.Spec.ID))
	require.NoError(t, os.WriteFile(filepath.Join(d.data, "keeper-registry", "broken.json"), []byte("{"), 0o600))
	d.clean(http.StatusOK, d.run)
	require.DirExists(t, keeperBase(d.data, d.run))
}
