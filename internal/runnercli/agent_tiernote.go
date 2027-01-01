package runnercli

import "iamhero.dev/internal/runner/proto"

// tierNote adds the hub's tier line. The hub built it from the owner's tier
// set; it is trimmed to one line and a size here so a wrong hub cannot put a
// block of text into the prompt.
func tierNote(r *proto.Run) string {
	note := proto.CutTierNote(r.TierNote)
	if note == "" {
		return ""
	}
	return "\n" + note
}
