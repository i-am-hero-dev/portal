package runnercli

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/i-am-hero-dev/agents/agent"

	"iamhero.dev/internal/runner/proto"
	"iamhero.dev/pkg/secretmark"
)

// marksFile lies next to the keeper's own files and goes with them.
const marksFile = "secret-marks.json"

// markSecrets saves what recognises the credentials of a run, not the values,
// so a restarted runner still masks them. The credentials stay in the gateway
// and never reach the agent; masking them in its events is the second line,
// should one ever be echoed back.
func (p *keeperPool) markSecrets(r *proto.Run) error {
	values := []string{r.MCPToken, r.EndpointKey}
	if ep, err := LoadHostEndpoint(); err == nil {
		values = append(values, ep.Key)
	}
	return p.addMarks(r.ID, values...)
}

// addMarks adds to the marks of the run. A retry brings new credentials; the
// old ones may still be in the conversation.
func (p *keeperPool) addMarks(run string, values ...string) error {
	marks, err := p.savedMarks(run)
	if err != nil {
		return err
	}
	if marks, err = secretmark.Extend(marks, values...); err != nil {
		return fmt.Errorf("mark run credentials: %w", err)
	}
	raw, err := json.Marshal(marks)
	if err != nil {
		return fmt.Errorf("mark run credentials: %w", err)
	}
	dir := keeperBase(p.data, run)
	if err = os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("mark run credentials: %w", err)
	}
	if err = os.WriteFile(filepath.Join(dir, marksFile), raw, 0o600); err != nil {
		return fmt.Errorf("mark run credentials: %w", err)
	}
	return nil
}

// secretMarks reads them back. A session started by an older runner has no
// file; the hub masks the credentials it handed out in any case.
func (p *keeperPool) secretMarks(run string) ([]secretmark.Mark, error) {
	marks, err := p.savedMarks(run)
	if err != nil {
		return nil, err
	}
	// This machine's own key may have been replaced since the start.
	if ep, e := LoadHostEndpoint(); e == nil {
		return secretmark.Extend(marks, ep.Key)
	}
	return marks, nil
}

func (p *keeperPool) savedMarks(run string) ([]secretmark.Mark, error) {
	var marks []secretmark.Mark
	raw, err := os.ReadFile(filepath.Join(keeperBase(p.data, run), marksFile))
	if err == nil {
		err = json.Unmarshal(raw, &marks)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read secret marks: %w", err)
	}
	return marks, nil
}

// maskEvent returns the event without the marked values, in every field.
func maskEvent(e *agent.Event, marks []secretmark.Mark) (*agent.Event, error) {
	if len(marks) == 0 {
		return e, nil
	}
	raw, err := json.Marshal(e)
	if err != nil {
		return nil, err
	}
	if raw, err = secretmark.MaskJSON(raw, marks); err != nil {
		return nil, err
	}
	var out agent.Event
	if err = json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
