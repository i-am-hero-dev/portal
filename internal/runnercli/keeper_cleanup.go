package runnercli

import (
	"context"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/i-am-hero-dev/agents/host"
	"go.uber.org/zap"

	"iamhero.dev/internal/runner/model"
	"iamhero.dev/internal/runner/proto"
)

// droppedPrefix marks a keeper folder on its way out; the inventory does not see it.
const droppedPrefix = ".dropped-"

// cleanupWait bounds all the calls of one cleanup together: live sessions wait to be
// taken over, and the hub gives them up when that lasts.
var cleanupWait = 15 * time.Second

// dropEndedKeepers removes the folder and the registry rows of runs the hub has ended and
// that hold nothing to deliver or answer. Call it before any session is opened.
func (c *Client) dropEndedKeepers(ctx context.Context, data string, log *zap.Logger) {
	if data == "" {
		return
	}
	removeDropped(data, log)
	reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	if err != nil {
		log.Warn("remove ended keepers", zap.Error(err))
		return
	}
	left := leftKeepers(data, reg, log)
	maps.DeleteFunc(left, func(run string, rows []host.Record) bool { return !nothingLeftIn(data, run, rows) })
	if len(left) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, cleanupWait)
	defer cancel()
	for ask := range slices.Chunk(slices.Sorted(maps.Keys(left)), proto.MaxEndedRuns) {
		ended, err := c.endedRuns(ctx, ask)
		if err != nil {
			log.Warn("ask which runs have ended, their keepers stay", zap.Error(err))
			return
		}
		for _, run := range ended {
			rows, ok := left[run]
			if !ok || !agentsGone(ctx, data, run, rows, log) {
				continue
			}
			if err = dropKeeper(data, reg, run, rows); err != nil {
				log.Warn("remove an ended keeper", zap.String("run", run), zap.Error(err))
				continue
			}
			log.Info("removed an ended keeper", zap.String("run", run))
		}
	}
}

func (c *Client) endedRuns(ctx context.Context, runs []string) ([]string, error) {
	var reply proto.EndedRunsReply
	err := c.post(ctx, proto.PathEndedRuns, proto.EndedRunsRequest{Runs: runs}, &reply)
	return reply.Ended, err
}

// leftKeepers are the runs that have a keeper folder or a registry row, with their rows.
func leftKeepers(data string, reg *host.Registry, log *zap.Logger) map[string][]host.Record {
	rows, damaged := reg.Load()
	left := map[string][]host.Record{}
	for i := range rows {
		run, pipeline := rows[i].Spec.Options["runID"], rows[i].Spec.Options["pipeline"]
		if runIDRe.MatchString(run) && (pipeline == keeperPipeline || pipeline == model.CodexPipeline) {
			left[run] = append(left[run], rows[i])
		}
	}
	// A folder without a row may belong to a row that cannot be read.
	if len(damaged) > 0 {
		return left
	}
	dirs, err := os.ReadDir(filepath.Join(data, "keepers"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		log.Warn("remove ended keepers", zap.Error(err))
	}
	for _, d := range dirs {
		if run := d.Name(); d.IsDir() && runIDRe.MatchString(run) {
			if _, ok := left[run]; !ok {
				left[run] = nil
			}
		}
	}
	return left
}

// dropKeeper takes the folder away in one step and only then forgets the rows.
func dropKeeper(data string, reg *host.Registry, run string, rows []host.Record) error {
	gone := filepath.Join(data, "keepers", droppedPrefix+run)
	err := os.Rename(keeperBase(data, run), gone)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	for i := range rows {
		if err = reg.Delete(rows[i].Spec.ID); err != nil {
			return err
		}
	}
	return os.RemoveAll(gone)
}

// removeDropped finishes the removals an earlier process did not.
func removeDropped(data string, log *zap.Logger) {
	dirs, err := filepath.Glob(filepath.Join(data, "keepers", droppedPrefix+"*"))
	for _, dir := range dirs {
		err = errors.Join(err, os.RemoveAll(dir))
	}
	if err != nil {
		log.Warn("remove ended keepers", zap.Error(err))
	}
}
