package runnercli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/i-am-hero-dev/agents/host"
	"github.com/i-am-hero-dev/agents/keeper"
	"go.mongodb.org/mongo-driver/v2/bson"
	"iamhero.dev/internal/runner/model"
)

// maxCheckDetail is the longest detail of a doctor line that the hub takes, in bytes.
const maxCheckDetail = 300

type keeperOwner struct {
	epoch                       int64
	next                        int64
	hosted, stay                bool
	lostIssue                   string
	run, work, manager, backend string
	problem                     error
}

func keeperBase(data, run string) string { return filepath.Join(data, "keepers", run) }

// Inspect metadata without attaching: an attach would fence the controller.
func inspectKeeper(data, run string) (bool, error) {
	base := keeperBase(data, run)
	dirs, err := os.ReadDir(base)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return true, err
	}
	live := false
	for _, d := range dirs {
		n, e := strconv.Atoi(d.Name())
		if e != nil || n < 1 || !d.IsDir() {
			continue
		}
		path := filepath.Join(base, d.Name())
		info, e := keeper.ReadInfo(path)
		if e != nil {
			return true, e
		}
		if info.Version != keeper.Version {
			return true, keeper.ErrVersion
		}
		if _, e = keeper.ReadExit(path); e == nil {
			continue
		}
		if info.KeeperPID <= 0 {
			return true, errors.New("invalid keeper pid")
		}
		if !errors.Is(syscall.Kill(info.KeeperPID, 0), syscall.ESRCH) {
			live = true
		}
	}
	return live, nil
}

func checkKeeperVersion(data string, s *host.Spec) error {
	if s.Options["keeperVersion"] != strconv.Itoa(keeper.Version) {
		return keeper.ErrVersion
	}
	_, err := inspectKeeper(data, s.Options["runID"])
	return err
}

func keeperInventory(data string) []keeperOwner {
	if data == "" {
		return nil
	}
	dirs, err := os.ReadDir(filepath.Join(data, "keepers"))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return []keeperOwner{{problem: err}}
	}
	records := map[string]host.Spec{}
	next := map[string]int64{}
	blocked := map[string]bool{}
	var out []keeperOwner
	reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	if err == nil {
		rows, problems := reg.Load()
		for _, e := range problems {
			out = append(out, keeperOwner{problem: e})
		}
		for i := range rows {
			row := &rows[i]
			if row.Kept {
				records[row.Spec.Options["runID"]] = row.Spec
				next[row.Spec.ID] = row.NextSeq
				// Host clears Blockers once it records a closed approval in Intervention.
				blocked[row.Spec.ID] = len(row.Pending) > 0 || row.Recovery != nil && (len(row.Recovery.Blockers) > 0 || strings.Contains(row.Recovery.Intervention, "waited for a decision"))
			}
		}
	} else {
		out = append(out, keeperOwner{problem: err})
	}
	for _, d := range dirs {
		oid, parseErr := bson.ObjectIDFromHex(d.Name())
		run := oid.Hex()
		if !d.IsDir() || parseErr != nil || run != d.Name() {
			continue
		}
		live, problem := inspectKeeper(data, run)
		if !live {
			continue
		}
		spec, ok := records[run]
		delete(records, run)
		if problem == nil {
			if !ok {
				problem = errors.New("missing keeper record")
			} else if spec.Options["keeperVersion"] != strconv.Itoa(keeper.Version) {
				problem = keeper.ErrVersion
			}
		}
		if spec.WorkDir == "" {
			if work, e := os.ReadFile(filepath.Join(keeperBase(data, run), "workspace")); e == nil && filepath.IsAbs(string(work)) {
				spec.WorkDir = string(work)
			} else {
				spec.WorkDir = filepath.Join(data, "runs", run)
			}
		}
		epoch, parseErr := strconv.ParseInt(spec.Options["leaseEpoch"], 10, 64)
		if parseErr != nil {
			epoch = 0
		}
		out = append(out, keeperOwner{epoch: epoch, next: next[spec.ID], hosted: spec.Options["pipeline"] == keeperPipeline, stay: spec.Options["stay"] != "", run: run, work: spec.WorkDir, manager: spec.Options["keeperManager"], backend: spec.Options["backend"], problem: problem})
	}
	// A dead keeper can leave a valid registry even if its entire directory vanished.
	for run := range records {
		spec := records[run]
		if runIDRe.MatchString(run) && spec.Options["pipeline"] == model.CodexPipeline {
			out = append(out, keeperOwner{run: run, work: spec.WorkDir, next: next[spec.ID], hosted: true, backend: model.CodexPipeline, manager: spec.Options["keeperManager"]})
			continue
		}
		if !runIDRe.MatchString(run) || spec.Options["pipeline"] != keeperPipeline {
			continue
		}
		issue := model.KeeperLost
		if blocked[spec.ID] {
			issue = model.KeeperBlocked
		}
		out = append(out, keeperOwner{run: run, work: spec.WorkDir, next: next[spec.ID], hosted: true, stay: spec.Options["stay"] != "", backend: spec.Options["backend"], lostIssue: issue})
	}
	return out
}

func keeperChecks(cfg *Config) []model.Check {
	owners := keeperInventory(cfg.DataDir)
	checks := make([]model.Check, 0, len(owners))
	for _, o := range owners {
		c := model.Check{Name: model.KeeperLine + o.run, Level: model.CheckOK, Detail: o.manager}
		if o.lostIssue != "" {
			c.Level = model.CheckWarn
			c.Detail = model.RecoveryReason(o.lostIssue)
		}
		if o.problem != nil {
			c.Level = model.CheckWarn
			c.Detail = fmt.Sprintf("%s needs attention: %v", o.manager, o.problem)
		}
		if len(c.Detail) > maxCheckDetail { // the hub refuses a longer one
			c.Detail = strings.ToValidUTF8(c.Detail[:maxCheckDetail], "")
		}
		checks = append(checks, c)
	}
	return checks
}

func keeperOwns(owners []keeperOwner, name, label string) bool {
	for _, o := range owners {
		if o.run == "" || o.lostIssue != "" {
			continue
		}
		if strings.Contains(name, o.run) || isAgentName(label, o.run) {
			return true
		}
	}
	return false
}

func keeperProtects(owners []keeperOwner, path string) bool {
	for _, o := range owners {
		if o.work == "" || o.run == "" {
			continue
		}
		rel, err := filepath.Rel(path, o.work)
		if err == nil && filepath.IsLocal(rel) || strings.HasPrefix(filepath.Clean(path), filepath.Clean(o.work)+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
