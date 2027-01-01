package runnercli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
)

var (
	errNoConversation = errors.New("the session's file holds no conversation")
	// errCutConversation: there is a conversation, but the file ends in the
	// middle of a record or holds something else.
	errCutConversation = errors.New("the session's file is damaged or cut off")
)

// checkConversation makes sure that a session file has something to resume:
// at least one message of the user and one answer, both of this session.
// Claude also writes records about the session itself (its title, a mode); a
// file with only those opens as an empty session.
func checkConversation(path, session string) error {
	f, err := os.Open(path) //nolint:gosec // a uuid in Claude's own folder
	if err != nil {
		return err
	}
	defer f.Close() //nolint:errcheck // read-only
	asked, answered := false, false
	dec := json.NewDecoder(bufio.NewReader(f))
	for {
		var rec struct {
			Type      string `json:"type"`
			Session   string `json:"sessionId"`
			Sidechain bool   `json:"isSidechain"`
			Meta      bool   `json:"isMeta"`
			Message   struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"message"`
		}
		err = dec.Decode(&rec)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			err = fmt.Errorf("%w: %w", errCutConversation, err)
			break
		}
		if rec.Session != session || rec.Sidechain || rec.Meta || rec.Type != rec.Message.Role || !hasContent(rec.Message.Content) {
			continue
		}
		asked = asked || rec.Type == "user"
		answered = answered || rec.Type == "assistant"
	}
	if !asked || !answered {
		return errNoConversation
	}
	if errors.Is(err, errCutConversation) {
		return err
	}
	return nil
}

func hasContent(raw json.RawMessage) bool {
	switch string(raw) {
	case "", "null", `""`, "[]":
		return false
	}
	return true
}
