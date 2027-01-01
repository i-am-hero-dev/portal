package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/i-am-hero-dev/agents/host"

	"iamhero.dev/pkg/utc"
)

var errNoHandoff = errors.New("the conversation of this session is not on this machine: nothing was opened")

// thisProcess tells an owner that still runs from one that ended with an
// earlier runner process.
var thisProcess = newUUID()

// handoff says that an ended hosted session can be continued by hand on this
// machine: its conversation is in the owner's Claude folder and the folder the
// agent worked in is still runs/<Run>. Saved as handoffs/<session>.json, and
// read and written only under lockHandoffs.
type handoff struct {
	Run string `json:"run"`
	// Moving: the folder is on its way through handoffs/<session>. Saved
	// before the first rename, so an interrupted move can be finished.
	Moving bool `json:"moving,omitempty"`
	// Opened: the owner has had it open, so what is in the folder is theirs.
	Opened bool `json:"opened,omitempty"`
	// LiveRun is the hands-on run that has it open now.
	LiveRun string `json:"liveRun,omitempty"`
	// Process is the runner process that is moving it or has it open.
	Process string    `json:"process,omitempty"`
	Used    time.Time `json:"used"`
}

func handoffPath(data, session string) string {
	return filepath.Join(data, "handoffs", session+".json")
}

// lockHandoffs serializes keeping, opening, releasing and sweeping.
func lockHandoffs(data string) (func(), error) {
	path := filepath.Join(data, "handoffs", "records")
	mu, _ := registryLocks.LoadOrStore(path, &sync.Mutex{})
	return (&Registry{path: path, mu: mu.(*sync.Mutex)}).lock() //nolint:forcetypeassert // the map holds only *sync.Mutex
}

// save replaces the record in one step: a crash leaves the old or the new one.
func (h *handoff) save(data, session string) error {
	h.Used = utc.Now()
	raw, err := json.Marshal(h)
	if err != nil {
		return err
	}
	dst := handoffPath(data, session)
	if err = os.WriteFile(dst+".new", raw, 0o600); err != nil {
		return fmt.Errorf("save the kept session: %w", err)
	}
	return os.Rename(dst+".new", dst)
}

func loadHandoff(data, session string) (*handoff, error) {
	if !sessionRe.MatchString(session) {
		return nil, fmt.Errorf("session id %q is not a uuid", session)
	}
	raw, err := os.ReadFile(handoffPath(data, session))
	if errors.Is(err, os.ErrNotExist) {
		return nil, errNoHandoff
	}
	if err != nil {
		return nil, fmt.Errorf("read the kept session: %w", err)
	}
	var h handoff
	if err = json.Unmarshal(raw, &h); err != nil {
		return nil, fmt.Errorf("read the kept session: %w", err)
	}
	if !runIDRe.MatchString(h.Run) {
		return nil, errors.New("the kept session names no run")
	}
	return &h, nil
}

// settle finishes what an earlier runner process left: a folder half way
// through its move goes back, and an owner that ended with that process is
// cleared. The owner's claude may have outlived the runner, so the folder
// counts as used now and stays its full time.
func (h *handoff) settle(data, session string) error {
	if h.Process == thisProcess || !h.Moving && h.LiveRun == "" {
		return nil
	}
	if h.Moving {
		if err := h.moveBack(data, session); err != nil {
			return err
		}
	}
	h.Moving, h.LiveRun, h.Process = false, "", ""
	return h.save(data, session)
}

func (h *handoff) moveBack(data, session string) error {
	aside, work := filepath.Join(data, "handoffs", session), filepath.Join(data, "runs", h.Run)
	if _, err := os.Lstat(aside); errors.Is(err, os.ErrNotExist) {
		return nil // it never left, or it is back
	}
	if _, err := os.Lstat(work); err == nil {
		return fmt.Errorf("both %s and %s exist: look at them and remove one", aside, work)
	}
	if err := os.MkdirAll(filepath.Dir(work), 0o700); err != nil {
		return err
	}
	if err := os.Rename(aside, work); err != nil {
		return fmt.Errorf("put the session's folder back: %w", err)
	}
	// The clean-up stopped half way. While the host still knows the session,
	// it is adopted and cleaned again; otherwise nobody else would do it.
	reg, err := host.OpenRegistry(filepath.Join(data, "keeper-registry"))
	if err != nil {
		return err
	}
	rows, problems := reg.Load()
	if len(problems) > 0 {
		return errors.Join(problems...)
	}
	for i := range rows {
		if rows[i].Spec.ID == session {
			return nil
		}
	}
	return removeRunState(data, h.Run)
}

// removeRunState deletes what a hosted run had besides its work folder: its
// config with the credentials, the transcript and the keeper's journal.
func removeRunState(data, run string) error {
	root, err := os.OpenRoot(data)
	if err != nil {
		return err
	}
	defer root.Close() //nolint:errcheck // read-only handle
	for _, name := range []string{"claude", "keeper-transcripts", "keepers"} {
		if err = root.RemoveAll(filepath.Join(name, run)); err != nil {
			return err
		}
	}
	return nil
}
