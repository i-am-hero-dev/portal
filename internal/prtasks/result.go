package prtasks

import (
	"encoding/json"
	"fmt"
)

// Result is what one read of a pull request did.
type Result struct {
	// Behind: the list is not the one of the last commit, so no task was tied or untied.
	Behind bool `json:"behind,omitempty"`
	// Read is the revision that was compared, "" when nothing was.
	Read string `json:"read,omitempty"`
}

// UnmarshalJSON also reads the plain "behind" bool of a history recorded before.
func (r *Result) UnmarshalJSON(b []byte) error {
	if json.Unmarshal(b, &r.Behind) == nil {
		return nil
	}
	type plain Result
	if err := json.Unmarshal(b, (*plain)(r)); err != nil {
		return fmt.Errorf("decode the result of a read: %w", err)
	}
	return nil
}
