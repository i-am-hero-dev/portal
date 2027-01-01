package runnercli

import (
	"encoding/json"
	"strings"
)

// finding is one root cause as the reviewer named it at the end of a pass.
type finding struct {
	ID        string   `json:"id,omitempty"`
	Severity  string   `json:"severity"`
	RootCause string   `json:"root_cause"`
	Where     string   `json:"where,omitempty"`
	Cells     []string `json:"cells,omitempty"`
	Fix       string   `json:"fix,omitempty"`
}

// parseFindings reads the list that ends a pass. ok is false when there is none:
// that is not the same as a pass that found nothing.
func parseFindings(answer string) (found []finding, ok bool) {
	if strings.EqualFold(strings.Trim(answer, " \t\r\n.`'\"*"), "none") {
		return nil, true
	}
	// The list is the last thing in the answer; the text before may have braces too.
	for at := len(answer); ; {
		if at = strings.LastIndex(answer[:at], "{"); at < 0 {
			return nil, false
		}
		var list struct {
			Findings *[]finding `json:"findings"`
		}
		if json.NewDecoder(strings.NewReader(answer[at:])).Decode(&list) != nil || list.Findings == nil {
			continue
		}
		for i := range *list.Findings {
			if f := (*list.Findings)[i].tidy(); f.RootCause != "" || f.ID != "" {
				found = append(found, f)
			}
		}
		return found, len(found) == len(*list.Findings) // one without both has other field names
	}
}

// tidy puts each text in one line and leaves nothing out: a message is cut to its size
// only when it is written.
func (f *finding) tidy() finding {
	line := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	out := finding{ID: oneLine(f.ID, 20), Severity: strings.ToLower(oneLine(f.Severity, 20)), RootCause: line(f.RootCause), Where: line(f.Where), Fix: line(f.Fix)}
	for _, c := range f.Cells {
		out.Cells = append(out.Cells, line(c))
	}
	return out
}
